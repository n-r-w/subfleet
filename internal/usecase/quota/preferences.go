package quota

import (
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/samber/mo"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// Quota preference keys identify values in the shared settings schema.
const (
	fieldDisplayMode           = "display_mode"
	fieldDisabledSubscriptions = "disabled_subscriptions"
)

// preferenceReadWarning identifies a failed refresh of settings that leaves the last known values in use.
const preferenceReadWarning = "could not refresh quota preferences"

// preferences contains the effective global quota preferences.
type preferences struct {
	// mode controls the orientation of quota indicators.
	mode domainquota.DisplayMode
	// disabled includes saved IDs that are not currently configured.
	disabled map[string]struct{}
}

// enabled reports whether an ID may be monitored by default or explicit preference.
func (p preferences) enabled(id string) bool {
	_, disabled := p.disabled[id]
	return !disabled
}

// disabledIDs returns a stable, caller-owned display projection.
func (p preferences) disabledIDs() []string {
	return slices.Sorted(maps.Keys(p.disabled))
}

// readPreferences resolves and projects the daemon-wide quota settings.
func readPreferences(ctx context.Context, reader SettingsReader) (preferences, error) {
	ns, err := reader.Resolve(ctx, domainquota.SettingsNamespaceSpec().Namespace, mo.None[string]())
	if err != nil {
		return preferences{}, err
	}
	mode, _ := ns.String(fieldDisplayMode)
	disabled := ns.StringList(fieldDisabledSubscriptions)
	ids := make(map[string]struct{}, len(disabled))
	for _, id := range disabled {
		ids[id] = struct{}{}
	}
	return preferences{
		mode:     domainquota.DisplayMode(mode),
		disabled: ids,
	}, nil
}

// lockWithPreferences returns holding mu after checking preferences against the current registry revision.
// Settings I/O runs unlocked; a read superseded by another revision cannot overwrite fresher preferences.
// It returns a non-nil error when a newer revision cannot be read, preserving prior preferences for retry.
func (s *Service) lockWithPreferences(ctx context.Context) error {
	s.mu.Lock()
	for !s.closing {
		revision, _ := s.prefWake.RegistryState()
		if revision <= s.appliedPrefRev {
			return nil
		}
		s.mu.Unlock()
		prefs, err := readPreferences(ctx, s.settingsReader)
		if err != nil {
			slog.WarnContext(ctx, preferenceReadWarning, "error", err)
		}
		s.mu.Lock()
		if s.closing {
			return nil
		}
		if err != nil {
			return err
		}
		latest, _ := s.prefWake.RegistryState()
		if latest != revision {
			continue
		}
		if revision > s.appliedPrefRev {
			s.appliedPrefRev = revision
			s.applyPreferencesLocked(prefs)
		}
		return nil
	}
	return nil
}

// watchPreferences samples the wake channel before syncing so intervening writes cannot be lost.
func (s *Service) watchPreferences() {
	for s.lifetime.Err() == nil {
		_, wake := s.prefWake.RegistryState()
		_ = s.lockWithPreferences(s.lifetime)
		s.mu.Unlock()
		select {
		case <-s.lifetime.Done():
			return
		case <-wake:
		}
	}
}

// applyPreferencesLocked retires disabled work and requests freshness for newly enabled candidates.
func (s *Service) applyPreferencesLocked(next preferences) {
	previous := s.prefs
	if previous.mode == next.mode && maps.Equal(previous.disabled, next.disabled) {
		return
	}
	s.prefs = next
	for id, entry := range s.entries {
		switch {
		case previous.enabled(id) && !next.enabled(id):
			s.retireLocked(entry)
			entry.clearPending()
		case !previous.enabled(id) && next.enabled(id):
			if entry.state == candidateUnavailable {
				entry.state = candidateUnclassified
			}
			if s.connectedClients > 0 {
				s.admitLocked(entry, refreshFreshness)
			}
		}
	}
	s.notifier.NotifyQuotaChanged()
}

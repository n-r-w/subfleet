package quota

import (
	"bytes"
	"maps"
	"slices"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// candidateState records what the coordinator knows about subscription authentication.
type candidateState uint8

// A probe classifies an unknown candidate, including eligible candidates that failed to read quota.
const (
	candidateUnclassified candidateState = iota
	candidateEligible
	candidateUnavailable
)

// subscriptionEntry owns the cache and probe slot for one subscription ID.
type subscriptionEntry struct {
	// descriptor contains the identity and provider labels.
	descriptor SubscriptionDescriptor
	// backends lists configured names in ascending order, or is empty for a removed subscription.
	backends []string
	// probeBackend is the representative backend at backends[0].
	probeBackend config.Backend
	// state records the latest authentication classification.
	state candidateState
	// generation rejects results from retired probes.
	generation uint64
	// snapshot holds the last known measurements and metadata.
	snapshot mo.Option[domainquota.Snapshot]
	// lastSuccessAt dates the most recent complete observation for display.
	lastSuccessAt mo.Option[time.Time]
	// lastCompleteAt is the reference time for automatic freshness checks.
	lastCompleteAt mo.Option[time.Time]
	// lastProbeFinishedAt dates the most recent non-retired CLI probe completion for automatic cooldowns.
	lastProbeFinishedAt mo.Option[time.Time]
	// lastError preserves the latest complete probe diagnostic, if any.
	lastError mo.Option[string]
	// activeProbe reserves the slot until the worker has exited, even after cancellation.
	activeProbe *probeSlot
	// pendingReason records the highest-priority refresh queued while a probe slot drains or cools down.
	pendingReason refreshReason
	// debounceTimer delays automatic refreshes until a burst of turns has finished.
	debounceTimer *time.Timer
	// debounceGen rejects callbacks that were already runnable when stopped.
	debounceGen uint64
	// cooldownTimer defers automatic refreshes until the per-subscription CLI probe cooldown expires.
	cooldownTimer *time.Timer
	// cooldownGen rejects cooldown callbacks that were already runnable when stopped.
	cooldownGen uint64
}

// newEntry initializes a candidate with no previous measurements.
func newEntry(descriptor SubscriptionDescriptor, backend config.Backend) *subscriptionEntry {
	return &subscriptionEntry{
		descriptor:          descriptor,
		backends:            nil,
		probeBackend:        backend,
		state:               candidateUnclassified,
		generation:          0,
		snapshot:            mo.None[domainquota.Snapshot](),
		lastSuccessAt:       mo.None[time.Time](),
		lastCompleteAt:      mo.None[time.Time](),
		lastProbeFinishedAt: mo.None[time.Time](),
		lastError:           mo.None[string](),
		activeProbe:         nil,
		pendingReason:       refreshNone,
		debounceTimer:       nil,
		debounceGen:         0,
		cooldownTimer:       nil,
		cooldownGen:         0,
	}
}

// fresh reports whether a recent complete result can satisfy an automatic refresh request.
func (e *subscriptionEntry) fresh(now time.Time) bool {
	complete, ok := e.lastCompleteAt.Get()
	return ok && e.lastError.IsNone() && now.Sub(complete) < defaultFreshnessWindow
}

// autoCooldownRemaining returns how long an automatic CLI probe must wait after the previous probe finished.
func (e *subscriptionEntry) autoCooldownRemaining(now time.Time) time.Duration {
	finished, ok := e.lastProbeFinishedAt.Get()
	if !ok {
		return 0
	}
	remaining := defaultAutoProbeCooldown - now.Sub(finished)
	if remaining <= 0 {
		return 0
	}
	return remaining
}

// clearCache invalidates classification, measurements, freshness, and cooldown state for a replaced backend.
func (e *subscriptionEntry) clearCache() {
	e.state = candidateUnclassified
	e.snapshot = mo.None[domainquota.Snapshot]()
	e.lastSuccessAt = mo.None[time.Time]()
	e.lastCompleteAt = mo.None[time.Time]()
	e.lastProbeFinishedAt = mo.None[time.Time]()
	e.lastError = mo.None[string]()
}

// invalidateFreshness marks cached quota stale and fences an active pre-turn pull from re-warming it.
func (e *subscriptionEntry) invalidateFreshness() {
	e.lastCompleteAt = mo.None[time.Time]()
	if e.activeProbe != nil {
		e.activeProbe.offlineSettlement = true
	}
}

// applyProbeResult classifies the candidate, preserving cached data on failures and newer pushes on success.
func (e *subscriptionEntry) applyProbeResult(slot *probeSlot, result ProbeResult, err error) {
	snapshot, ok := result.Snapshot.Get()
	switch {
	case err != nil:
		e.recordProbeError(slot, err.Error())
	case result.Unavailable:
		if len(slot.pushedWindows) == 0 {
			e.clearCache()
			e.state = candidateUnavailable
		}
	case !ok:
		e.recordProbeError(slot, missingSnapshotError)
	default:
		snapshot = preservePushedData(snapshot, e.snapshot.OrEmpty(), slot)
		e.state = candidateEligible
		e.snapshot = mo.Some(snapshot)
		if !slot.completePush || snapshot.UpdatedAt.After(e.lastSuccessAt.OrEmpty()) {
			e.lastSuccessAt = mo.Some(snapshot.UpdatedAt)
		}
		if !slot.offlineSettlement {
			e.lastCompleteAt = e.lastSuccessAt
		}
		e.lastError = mo.None[string]()
	}
}

// recordProbeError marks cached quota stale unless a newer push already completed the single-group snapshot.
func (e *subscriptionEntry) recordProbeError(slot *probeSlot, message string) {
	e.state = candidateEligible
	if !slot.completePush || len(e.snapshot.OrEmpty().Groups) != 1 {
		e.lastError = mo.Some(message)
	}
}

// applyPushedGroup updates an identified group and reports whether it covered every window of a complete sole baseline.
func (e *subscriptionEntry) applyPushedGroup(snapshot *domainquota.Snapshot, observed mo.Option[domainquota.Group]) (
	mo.Option[string], bool,
) {
	group, ok := observed.Get()
	if !ok {
		return mo.None[string](), false
	}
	groups := snapshot.Groups
	soleMatch := e.lastCompleteAt.IsSome() && len(groups) == 1 && groups[0].ID == group.ID && len(group.Windows) > 0
	index := matchingGroup(groups, group.ID)
	if index < 0 && group.ID == "" {
		return mo.None[string](), false
	}
	groups = slices.Clone(groups)
	coveredAll := false
	if index >= 0 {
		group, coveredAll = mergeGroupWindows(groups[index], group)
		groups[index] = group
	} else {
		groups = append(groups, group)
	}
	snapshot.Groups = domainquota.NormalizeGroups(groups)
	return mo.Some(group.ID), soleMatch && coveredAll
}

// displayName distinguishes visible subscriptions of the same provider by their configured backend names.
func (e *subscriptionEntry) displayName(providers map[string]int) string {
	if providers[e.descriptor.ProviderLabel] > 1 {
		return e.backends[0]
	}
	return e.descriptor.ProviderLabel
}

// project exposes bounded summaries by default and copies details only when requested.
func (e *subscriptionEntry) project(
	providers map[string]int,
	enabled, detail bool,
) webcontroller.QuotaSubscriptionView {
	snapshot := e.snapshot.OrEmpty()
	name := e.displayName(providers)
	short := e.descriptor.ShortProviderLabel
	if providers[e.descriptor.ProviderLabel] > 1 {
		short = name
	}
	view := webcontroller.QuotaSubscriptionView{
		ID:             e.descriptor.SubscriptionID,
		Name:           name,
		ShortName:      short,
		Enabled:        enabled,
		Plan:           snapshot.Plan,
		UpdatedAt:      e.lastSuccessAt,
		HasError:       e.lastError.IsSome(),
		SummaryWindows: []domainquota.Window{},
		Credits:        mo.None[domainquota.Credits](),
		Error:          mo.None[string](),
		Groups:         nil,
	}
	if enabled && e.snapshot.IsSome() {
		if windows := summarizeTopBar(snapshot.Groups); len(windows) != 0 {
			view.SummaryWindows = windows
		}
	}
	if detail {
		view.Error = e.lastError
		view.Credits = snapshot.Credits
		view.Groups = domainquota.CloneGroups(snapshot.Groups)
	}
	return view
}

// discover groups configured quota-capable installations using the first name as representative.
func discover(cfg config.Config, collectors map[driver.Kind]Collector) map[string]*subscriptionEntry {
	entries := make(map[string]*subscriptionEntry)
	for _, name := range slices.Sorted(maps.Keys(cfg.Backends)) {
		backend := cfg.Backends[name]
		collector := collectors[backend.Driver]
		if collector == nil {
			continue
		}
		desc, ok := collector.ResolveSubscription(backend)
		if !ok {
			continue
		}
		entry := entries[desc.SubscriptionID]
		if entry == nil {
			entry = newEntry(desc, backend)
			entries[desc.SubscriptionID] = entry
		}
		entry.backends = append(entry.backends, name)
	}
	return entries
}

// equalBackend compares representative configurations without interpreting driver-specific inputs.
func equalBackend(a, b config.Backend) bool {
	return a.Driver == b.Driver && a.Profile == b.Profile && a.Bin == b.Bin &&
		slices.Equal(a.ExtraArgs, b.ExtraArgs) && maps.Equal(a.Env, b.Env) && bytes.Equal(a.Settings, b.Settings)
}

// ApplyConfig reconciles quota candidates with the active configuration.
func (s *Service) ApplyConfig(cfg config.Config) {
	prefErr := s.lockWithPreferences(s.lifetime)
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	if s.reconcileLocked(discover(cfg, s.collectors)) {
		s.notifier.NotifyQuotaChanged()
	}
	if prefErr == nil && s.connectedClients > 0 {
		s.refreshAllLocked(refreshFreshness)
	}
}

// reconcileLocked retires removed and replaced probes without giving away their slots early.
func (s *Service) reconcileLocked(next map[string]*subscriptionEntry) bool {
	changed := false
	for id, entry := range s.entries {
		replacement, exists := next[id]
		if !exists {
			if len(entry.backends) != 0 {
				s.retireLocked(entry)
				entry.backends = nil
				entry.pendingReason = refreshNone
				changed = true
			}
			if entry.activeProbe == nil {
				delete(s.entries, id)
			}
			continue
		}
		changed = s.updateCandidateLocked(entry, replacement) || changed
		delete(next, id)
	}
	if len(next) != 0 {
		maps.Copy(s.entries, next)
		changed = true
	}
	return changed
}

// updateCandidateLocked applies new representative inputs and labels to a surviving slot.
func (s *Service) updateCandidateLocked(entry, next *subscriptionEntry) bool {
	changed := entry.descriptor != next.descriptor || !slices.Equal(entry.backends, next.backends)
	if len(entry.backends) == 0 || !equalBackend(entry.probeBackend, next.probeBackend) {
		s.retireLocked(entry)
		entry.clearCache()
		changed = true
	} else if entry.state == candidateUnavailable {
		entry.state = candidateUnclassified
	}
	entry.descriptor = next.descriptor
	entry.backends = next.backends
	entry.probeBackend = next.probeBackend
	return changed
}

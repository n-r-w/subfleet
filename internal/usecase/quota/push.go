package quota

import (
	"slices"

	"github.com/samber/mo"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// observePush merges a session observation without performing settings or provider I/O.
func (s *Service) observePush(obs PushObservation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[obs.SubscriptionID]
	if !s.canRefreshLocked(entry) {
		return
	}
	snapshot := entry.snapshot.OrEmpty()
	groupID, complete := entry.applyPushedGroup(&snapshot, obs.Group)
	if groupID.IsNone() && obs.Plan.IsNone() && obs.Credits.IsNone() {
		return
	}
	if obs.Plan.IsSome() {
		snapshot.Plan = obs.Plan
	}
	if obs.Credits.IsSome() {
		snapshot.Credits = obs.Credits
	}
	snapshot.UpdatedAt = obs.ObservedAt
	entry.snapshot = mo.Some(snapshot)
	entry.state = candidateEligible
	if slot := entry.activeProbe; slot != nil {
		slot.recordPush(groupID, obs, complete)
	}
	if complete {
		entry.lastSuccessAt = mo.Some(obs.ObservedAt)
		entry.lastCompleteAt = entry.lastSuccessAt
		entry.lastError = mo.None[string]()
		s.stopDebounceLocked(entry)
	}
	s.notifier.NotifyQuotaChanged()
}

// preservePushedData overlays fields observed during a pull while keeping fields only the pull discovered.
func preservePushedData(pulled, cached domainquota.Snapshot, slot *probeSlot) domainquota.Snapshot {
	groups := slices.Clone(pulled.Groups)
	for _, group := range cached.Groups {
		if _, touched := slot.pushedGroups[group.ID]; !touched {
			continue
		}
		if idx := matchingGroup(groups, group.ID); idx >= 0 {
			group.Windows = mergeWindows(groups[idx].Windows, group.Windows)
			groups[idx] = group
		} else {
			groups = append(groups, group)
		}
	}
	pulled.Groups = domainquota.NormalizeGroups(groups)
	if slot.pushedPlan {
		pulled.Plan = cached.Plan
	}
	if slot.pushedCredits {
		pulled.Credits = cached.Credits
	}
	return pulled
}

// matchingGroup resolves an ID, allowing an unnamed push to target the only known group.
func matchingGroup(groups []domainquota.Group, id string) int {
	if id == "" {
		if len(groups) == 1 {
			return 0
		}
		return -1
	}
	return slices.IndexFunc(groups, func(group domainquota.Group) bool { return group.ID == id })
}

// mergeGroupWindows retains the established metadata of an existing bucket.
func mergeGroupWindows(cached, pushed domainquota.Group) domainquota.Group {
	cached.Windows = mergeWindows(cached.Windows, pushed.Windows)
	return cached
}

// mergeWindows updates matching windows by key, falling back to a known duration.
func mergeWindows(cached, pushed []domainquota.Window) []domainquota.Window {
	merged := slices.Clone(cached)
	for _, win := range pushed {
		idx := slices.IndexFunc(merged, func(current domainquota.Window) bool {
			return win.Key != "" && current.Key == win.Key
		})
		if idx < 0 && win.Duration > 0 {
			idx = slices.IndexFunc(
				merged,
				func(current domainquota.Window) bool { return current.Duration == win.Duration },
			)
		}
		if idx < 0 {
			merged = append(merged, win)
		} else {
			merged[idx] = win
		}
	}
	return merged
}

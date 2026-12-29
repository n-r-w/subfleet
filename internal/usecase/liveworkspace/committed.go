package liveworkspace

import (
	"slices"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// maxPendingRemovals bounds each feed independently of transport speed.
const maxPendingRemovals = 4096

// acceptGitHints merges explicit Git writes with the normal native debounce.
func (s *Service) acceptGitHints() {
	roots, overflow := s.hints.TakeGitHints()
	s.mu.Lock()
	defer s.mu.Unlock()
	for root := range s.gitBatches {
		if overflow || slices.Contains(roots, root) {
			s.queueGitDirty(root)
		}
	}
}

// acceptRemovals stops obsolete coverage and broadcasts confirmed identities to every stream.
func (s *Service) acceptRemovals() {
	items, overflow := s.removals.TakeRemovals()
	s.scheduler.cancelRemoved(items)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeds {
		if overflow {
			f.closeLocked()
			continue
		}
		for _, item := range items {
			f.removed[item] = struct{}{}
			for key, state := range f.interests {
				if owner, ok := state.grantOwner.Get(); ok && coversGrant(item, owner) {
					s.release(state)
					s.update(state, web.MonitorUnavailable, reasonGrant, "file grant owner was removed")
				} else if coversInterest(item, state.interest) {
					s.release(state)
					delete(f.interests, key)
				}
			}
		}
		if len(f.removed) > maxPendingRemovals {
			// An incomplete removal history is not authoritative. Require a reconnection.
			f.closeLocked()
		} else {
			f.notify()
		}
	}
}

// acceptGrantInvalidations retires coverage on revocation or eviction, not on disappearance of the file.
func (s *Service) acceptGrantInvalidations() {
	tokens, overflow := s.grantChanges.TakeInvalidatedGrants()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeds {
		for _, state := range f.interests {
			if token := state.interest.Token; token != "" && (overflow || slices.Contains(tokens, token)) {
				s.release(state)
				s.update(state, web.MonitorUnavailable, reasonGrant, "file grant is no longer valid")
			}
		}
	}
}

// coversGrant identifies token-only demand bound to the committed project or linked checkout.
func coversGrant(removed web.MonitorRemoved, owner GrantOwner) bool {
	return removed.ProjectKey == owner.ProjectKey && (removed.Kind == web.MonitorRemovedProject ||
		(removed.Kind == web.MonitorRemovedCheckout && removed.WorktreeID == owner.WorktreeID))
}

// coversInterest tests the exact committed identity before retiring a logical selector.
func coversInterest(owner web.MonitorRemoved, v web.MonitorInterest) bool {
	switch owner.Kind {
	case web.MonitorRemovedProject:
		return owner.ProjectKey == v.ProjectKey
	case web.MonitorRemovedCheckout:
		return owner.ProjectKey == v.ProjectKey && owner.WorktreeID == v.WorktreeID
	case web.MonitorRemovedTask:
		return owner.TaskID == v.TaskID
	case web.MonitorRemovedMember:
		return owner.SessionID == v.SessionID
	default:
		return false
	}
}

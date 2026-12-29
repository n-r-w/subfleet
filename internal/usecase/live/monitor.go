package live

import (
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

var (
	_ liveworkspace.GitHintSource           = (*Service)(nil)
	_ liveworkspace.RemovalSource           = (*Service)(nil)
	_ liveworkspace.GrantInvalidationSource = (*Service)(nil)
)

// maxMonitorPending bounds each notification class independently.
const maxMonitorPending = 4096

// monitorQueue coalesces distinct commits under the owning service lock.
type monitorQueue[T comparable] struct {
	// wake signals a nonempty or overflowed queue.
	wake chan struct{}
	// items deduplicates pending identities.
	items map[T]struct{}
	// overflow reports that the exact set is no longer available.
	overflow bool
}

// newMonitorQueue starts with no pending work.
func newMonitorQueue[T comparable]() monitorQueue[T] {
	return monitorQueue[T]{
		wake:     make(chan struct{}, 1),
		items:    make(map[T]struct{}),
		overflow: false,
	}
}

// put records one distinct identity without blocking its producer.
func (q *monitorQueue[T]) put(item T) {
	if q.overflow {
		return
	}
	q.items[item] = struct{}{}
	if len(q.items) > maxMonitorPending {
		clear(q.items)
		q.overflow = true
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// take drains a batch with the overflow flag that belongs to it.
func (q *monitorQueue[T]) take() ([]T, bool) {
	items, overflow := slices.Collect(maps.Keys(q.items)), q.overflow
	clear(q.items)
	q.overflow = false
	return items, overflow
}

// RegistryState returns the latest registry/configuration revision and next wake.
func (s *Service) RegistryState() (revision int64, wake <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registryRev, s.registryWake
}

// NotifyGitChanged wakes legacy streams and publishes the scoped Git hint without a registry wake.
func (s *Service) NotifyGitChanged(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifyLegacyWorkspaceLocked()
	s.gitHints.put(root)
}

// notifyLegacyWorkspaceLocked preserves the legacy combination of registry and Git changes.
func (s *Service) notifyLegacyWorkspaceLocked() {
	s.workspaceRev++
	close(s.workspaceWake)
	s.workspaceWake = make(chan struct{})
}

// GitHintWake exposes the wake for the daemon's single workspace monitor.
func (s *Service) GitHintWake() <-chan struct{} { return s.gitHints.wake }

// TakeGitHints consumes the batch of changed physical checkouts.
func (s *Service) TakeGitHints() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gitHints.take()
}

// NotifyOwnerRemoved publishes a committed identity independently of file observations.
func (s *Service) NotifyOwnerRemoved(item web.MonitorRemoved) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removals.put(item)
}

// RemovalWake exposes the wake for committed owner removals.
func (s *Service) RemovalWake() <-chan struct{} { return s.removals.wake }

// TakeRemovals consumes the distinct committed removals.
func (s *Service) TakeRemovals() ([]web.MonitorRemoved, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removals.take()
}

// NotifyGrantInvalidated publishes cache revocation without logging tokens.
func (s *Service) NotifyGrantInvalidated(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidatedGrants.put(token)
}

// GrantWake exposes the wake for invalidated grants.
func (s *Service) GrantWake() <-chan struct{} { return s.invalidatedGrants.wake }

// TakeInvalidatedGrants consumes the pending token invalidations.
func (s *Service) TakeInvalidatedGrants() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invalidatedGrants.take()
}

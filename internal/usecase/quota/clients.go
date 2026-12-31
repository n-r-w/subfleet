package quota

import (
	"sync"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// AttachClient admits automatic refreshes while the client is connected.
func (s *Service) AttachClient() func() {
	prefErr := s.lockWithPreferences(s.lifetime)
	defer s.mu.Unlock()
	if s.closing {
		return func() {}
	}
	s.connectedClients++
	if s.connectedClients == 1 {
		ticker := time.NewTicker(defaultPollInterval)
		stop := make(chan struct{})
		s.stopPolling = stop
		s.workers.Go(func() { s.poll(ticker, stop) })
	}
	if prefErr == nil {
		s.refreshAllLocked(refreshFreshness)
	}
	return sync.OnceFunc(s.detachClient)
}

// detachClient stops automatic work after the last client leaves without canceling active probes.
func (s *Service) detachClient() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connectedClients--
	if s.connectedClients != 0 {
		return
	}
	s.stopPollingLocked()
	for _, entry := range s.entries {
		discardedTurn := entry.debounceTimer != nil || entry.pendingReason == refreshForced
		s.stopDebounceLocked(entry)
		s.stopCooldownLocked(entry)
		if entry.pendingReason != refreshManual {
			entry.pendingReason = refreshNone
		}
		if discardedTurn {
			entry.invalidateFreshness()
		}
	}
}

// stopPollingLocked terminates the current periodic loop.
func (s *Service) stopPollingLocked() {
	if s.stopPolling != nil {
		close(s.stopPolling)
		s.stopPolling = nil
	}
}

// poll runs a single connection-scoped ticker until its owner detaches or shuts down.
func (s *Service) poll(ticker *time.Ticker, stop <-chan struct{}) {
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.pollOnce(stop)
		}
	}
}

// pollOnce ignores a queued tick after detach, including after a replacement loop is started.
func (s *Service) pollOnce(stop <-chan struct{}) {
	prefErr := s.lockWithPreferences(s.lifetime)
	defer s.mu.Unlock()
	if prefErr == nil && s.stopPolling == stop && s.connectedClients > 0 {
		s.refreshAllLocked(refreshPeriodic)
	}
}

// NotifyTurnSettled refreshes the subscription used by a completed turn, not its current backend mapping.
func (s *Service) NotifyTurnSettled(kind driver.Kind, launchSnapshot []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	collector := s.collectors[kind]
	if s.closing || collector == nil {
		return
	}
	desc, ok := collector.ResolvePreparedSubscription(launchSnapshot)
	if !ok {
		return
	}
	entry := s.entries[desc.SubscriptionID]
	if !s.canRefreshLocked(entry) {
		return
	}
	if s.connectedClients == 0 {
		entry.invalidateFreshness()
		return
	}
	// A newer settlement supersedes work queued by an earlier trailing timer.
	if entry.pendingReason == refreshForced {
		entry.pendingReason = refreshNone
		s.stopCooldownLocked(entry)
	}
	s.stopDebounceLocked(entry)
	generation, activeAtSettlement := entry.debounceGen, entry.activeProbe
	s.workers.Add(1)
	entry.debounceTimer = time.AfterFunc(defaultTurnDebounce, func() {
		defer s.workers.Done()
		s.refreshAfterTurn(entry, generation, activeAtSettlement)
	})
}

// stopDebounceLocked invalidates a timer callback even if it is already waiting to enter the lock.
func (s *Service) stopDebounceLocked(entry *subscriptionEntry) {
	entry.debounceGen++
	if entry.debounceTimer != nil {
		if entry.debounceTimer.Stop() {
			s.workers.Done()
		}
		entry.debounceTimer = nil
	}
}

// refreshAfterTurn admits a forced pull only for the current trailing timer.
func (s *Service) refreshAfterTurn(entry *subscriptionEntry, generation uint64, activeAtSettlement *probeSlot) {
	prefErr := s.lockWithPreferences(s.lifetime)
	defer s.mu.Unlock()
	if generation != entry.debounceGen {
		return
	}
	entry.debounceTimer = nil
	// A pull that started after settlement already covers this turn.
	if entry.activeProbe != nil && entry.activeProbe != activeAtSettlement {
		return
	}
	if prefErr != nil {
		return
	}
	s.admitLocked(entry, refreshForced)
}

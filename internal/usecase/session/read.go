package session

import (
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// WriteFault returns the live write-fault snapshot for sessionID, if one is active.
func (s *Service) WriteFault(sessionID string) (state.View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fault, ok := s.faults[sessionID]
	return fault, ok
}

// SubscribeChanges returns the channel closed on the next committed-state or write-fault change.
func (s *Service) SubscribeChanges() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake
}

// Shutdown returns the channel closed when the session service begins shutting down.
func (s *Service) Shutdown() <-chan struct{} {
	return s.shutdown
}

// notify broadcasts a committed-state change without blocking the actor.
func (s *Service) notify(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.faults, id)
	s.broadcastLocked()
	s.signalHistoryLocked(id)
}

// publishFault broadcasts an active write fault at its last committed history boundary.
func (s *Service) publishFault(view state.View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[view.ID] = view
	s.broadcastLocked()
}

// broadcastLocked wakes all current subscribers while holding the manager lock.
func (s *Service) broadcastLocked() {
	close(s.wake)
	s.wake = make(chan struct{})
}

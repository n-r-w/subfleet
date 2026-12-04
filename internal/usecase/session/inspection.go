package session

import (
	"maps"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// InspectLiveSessions snapshots overlays without accessing mutable actor state.
func (s *Service) InspectLiveSessions() (faults map[string]state.View, hints map[string]state.AttachHint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.faults), maps.Clone(s.hints)
}

// SubscribeHistory registers a coalescing wakeup for committed changes to one session.
func (s *Service) SubscribeHistory(id string) (notifications <-chan struct{}, release func()) {
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	if s.history[id] == nil {
		s.history[id] = make(map[chan struct{}]struct{})
	}
	s.history[id][wake] = struct{}{}
	s.mu.Unlock()
	return wake, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.history[id], wake)
		if len(s.history[id]) == 0 {
			delete(s.history, id)
		}
	}
}

// signalHistoryLocked wakes registered readers without blocking the actor.
func (s *Service) signalHistoryLocked(id string) {
	for wake := range s.history[id] {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// setAttachHint publishes only the safe attach target while the actor holds the handle.
func (s *Service) setAttachHint(id string, hint state.AttachHint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hint == (state.AttachHint{}) {
		delete(s.hints, id)
		return
	}
	s.hints[id] = hint
}

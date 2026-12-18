package session

import (
	"context"
	"log/slog"
	"maps"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// InspectLiveFaults snapshots write faults without copying attach hints.
func (s *Service) InspectLiveFaults() map[string]state.View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.faults)
}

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

// RecordWorkflowEvent appends a committed delegated workflow change to session history and wakes live readers.
func (s *Service) RecordWorkflowEvent(ctx context.Context, sessionID string, event workflow.Event) {
	s.mu.Lock()
	if a := s.resident[sessionID]; a != nil {
		req := workflowEventRequest{
			event: event,
			done:  make(chan struct{}),
		}
		a.workflowEvents = append(a.workflowEvents, req)
		select {
		case a.wake <- struct{}{}:
		default:
		}
		s.mu.Unlock()
		select {
		case <-req.done:
		case <-ctx.Done():
		}
		return
	}
	s.mu.Unlock()
	if err := s.repo.AppendWorkflowEvent(ctx, sessionID, event); err != nil {
		slog.WarnContext(
			ctx,
			"record workflow event in session history",
			"session_id", sessionID,
			"run_id", event.RunID,
			"error", err,
		)
		return
	}
	s.mu.Lock()
	s.broadcastLocked()
	s.signalHistoryLocked(sessionID)
	s.mu.Unlock()
}

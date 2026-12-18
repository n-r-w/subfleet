package session

import (
	"context"
	"log/slog"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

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
	s.appendWorkflowEvent(ctx, sessionID, event, false)
}

// appendWorkflowEvent wakes readers without changing execution or retiring a write fault.
// Only events received by a resident actor count towards its last activity.
func (s *Service) appendWorkflowEvent(
	ctx context.Context, sessionID string, event workflow.Event, recordActivity bool,
) {
	if err := s.repo.AppendWorkflowEvent(ctx, sessionID, event, recordActivity); err != nil {
		slog.WarnContext(
			ctx,
			"record workflow event in session history",
			"session_id", sessionID,
			"run_id", event.RunID,
			"error", err,
		)
		return
	}
	s.live.WorkflowCommitted(sessionID)
}

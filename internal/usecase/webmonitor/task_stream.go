package webmonitor

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// taskSignal constructs a StreamEvent carrying only the given event kind.
func taskSignal(kind web.StreamEventKind) web.StreamEvent {
	return web.StreamEvent{
		Kind:              kind,
		DeletedTaskIDs:    nil,
		FleetRev:          0,
		Session:           mo.None[web.SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[web.TranscriptPatchesEvent](),
		Activity:          mo.None[web.TaskActivity](),
	}
}

// drainActivity reads the next task activity page when draining is active and the queue is empty.
func (s *transcriptStream) drainActivity(ctx context.Context) error {
	if !s.drainTask || len(s.pending) != 0 {
		return nil
	}
	return s.readTask(ctx)
}

// readTask drains after the last delivered activity, never the execution revision.
func (s *transcriptStream) readTask(ctx context.Context) error {
	page, gap, err := s.service.repo.ReadTaskActivity(ctx, s.task, s.cursor, historyPageSize)
	if err != nil {
		return err
	}
	s.drainTask = len(page) == historyPageSize
	if gap {
		s.pending = append(s.pending, taskSignal(web.StreamEventTaskReset))
		return nil
	}
	for i := range page {
		event := taskSignal(web.StreamEventTaskActivity)
		event.Activity = mo.Some(s.service.taskActivity(s.task, &page[i]))
		s.cursor = page[i].Cursor
		s.pending = append(s.pending, event)
	}
	return nil
}

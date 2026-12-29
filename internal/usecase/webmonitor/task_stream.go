package webmonitor

import (
	"cmp"
	"context"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// managedToolKey identifies a native invocation or journal call across activity pages.
type managedToolKey struct {
	attempt int64  // Owning managed attempt.
	id      string // Native tool ID within that attempt.
}

// taskSignal constructs a StreamEvent carrying only the given event kind.
func taskSignal(kind web.StreamEventKind) web.StreamEvent {
	return web.StreamEvent{
		Monitor:           mo.None[web.MonitorEvent](),
		Kind:              kind,
		DeletedTaskIDs:    nil,
		FleetRev:          0,
		WorkspaceRev:      mo.None[int64](),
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
	s.drainTask = page.More
	if gap {
		clear(s.observedTools)
		clear(s.failedTools)
		clear(s.pendingDiagnostics)
		s.pending = append(s.pending, taskSignal(web.StreamEventTaskReset))
		return nil
	}
	rows, attempts := projectTaskPage(page)
	s.queueToolCorrections(attempts)
	for i := range rows {
		row := &rows[i]
		s.service.addTaskFileLinks(s.task, page.Rows[i].ManagedCWD, row)
		s.observeTaskTool(row)
		s.queueTaskActivity(row)
		s.cursor = row.Cursor
	}
	return nil
}

// queueToolCorrections updates previously sent rows without advancing the resumable cursor.
func (s *transcriptStream) queueToolCorrections(attempts map[int64]attemptProjection) {
	var changed []*web.TaskActivity
	for key := range s.observedTools {
		attempt, ok := attempts[key.attempt]
		if !ok {
			continue
		}
		row := s.observedTools[key]
		hidden := attempt.hidden(key.id, row.Cursor)
		if hidden == row.Hidden {
			continue
		}
		row.Hidden = hidden
		s.observedTools[key] = row
		row.Update = true
		changed = append(changed, &row)
	}
	for cursor := range s.failedTools {
		row := s.failedTools[cursor]
		c := row.Chat.OrEmpty()
		detail, found := attempts[c.AttemptID].diagnostics[cursor]
		if found && detail != c.Diagnostic {
			c.Diagnostic = detail
			row.Chat, row.Update = mo.Some(c), true
			s.failedTools[cursor] = row
			changed = append(changed, &row)
		}
	}
	for key := range s.pendingDiagnostics {
		row := s.pendingDiagnostics[key]
		if attempt, found := attempts[key.attempt]; found && row.Hidden != attempt.failedJournal[key.id] {
			row.Hidden, row.Update = !row.Hidden, true
			s.pendingDiagnostics[key] = row
			changed = append(changed, &row)
		}
	}
	slices.SortFunc(changed, func(a, b *web.TaskActivity) int { return cmp.Compare(a.Cursor, b.Cursor) })
	for _, row := range changed {
		s.queueTaskActivity(row)
	}
}

// observeTaskTool retains invocations and diagnostics whose visibility can still change in a later batch.
func (s *transcriptStream) observeTaskTool(row *web.TaskActivity) {
	c, ok := row.Chat.Get()
	if !ok {
		return
	}
	if row.Kind == execution.TurnFinished {
		s.releaseTaskObservations(c.AttemptID)
		return
	}
	if c.ToolFailed {
		s.observeTaskFailure(row, &c)
	}
	if c.ToolID == "" {
		return
	}
	key := managedToolKey{
		attempt: c.AttemptID,
		id:      c.ToolID,
	}
	if c.ToolFailed {
		delete(s.observedTools, key)
		return
	}
	if subfleetmcp.WorkflowMutationOp(c.ToolServer, c.Tool) == "" &&
		!subfleetmcp.IsVerifiedDelegation(c.ToolServer, c.Tool) {
		return
	}
	if s.observedTools == nil {
		s.observedTools = make(map[managedToolKey]web.TaskActivity)
	}
	s.observedTools[key] = *row
}

// observeTaskFailure keeps both sides of diagnostic pairing until the attempt settles.
func (s *transcriptStream) observeTaskFailure(row *web.TaskActivity, c *chat.Item) {
	if c.CallID != "" {
		if c.Diagnostic == "" || c.AttemptID == 0 ||
			subfleetmcp.WorkflowMutationOp(client.SubfleetServerKey, c.Tool) == "" {
			return
		}
		if s.pendingDiagnostics == nil {
			s.pendingDiagnostics = make(map[managedToolKey]web.TaskActivity)
		}
		s.pendingDiagnostics[managedToolKey{
			attempt: c.AttemptID,
			id:      c.CallID,
		}] = *row
		return
	}
	if row.Kind == execution.EventKind(execution.ToolResult) &&
		subfleetmcp.WorkflowMutationOp(c.ToolServer, c.Tool) != "" {
		if s.failedTools == nil {
			s.failedTools = make(map[int64]web.TaskActivity)
		}
		s.failedTools[row.Cursor] = *row
	}
}

// releaseTaskObservations drops rows after the journaled turn boundary ends their correlation window.
func (s *transcriptStream) releaseTaskObservations(attempt int64) {
	for cursor := range s.failedTools {
		row := s.failedTools[cursor]
		if row.Chat.OrEmpty().AttemptID == attempt {
			delete(s.failedTools, cursor)
		}
	}
	for key := range s.observedTools {
		if key.attempt == attempt {
			delete(s.observedTools, key)
		}
	}
	for key := range s.pendingDiagnostics {
		if key.attempt == attempt {
			delete(s.pendingDiagnostics, key)
		}
	}
}

// queueTaskActivity stages a new task fact or a keyed visibility correction.
func (s *transcriptStream) queueTaskActivity(row *web.TaskActivity) {
	event := taskSignal(web.StreamEventTaskActivity)
	event.Activity = mo.Some(*row)
	s.pending = append(s.pending, event)
}

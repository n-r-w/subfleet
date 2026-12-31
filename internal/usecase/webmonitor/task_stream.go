package webmonitor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// maxLiveCatchUpRows bounds every replay, including initial opens at cursor zero.
const maxLiveCatchUpRows = 200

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
		Sync:              mo.None[web.StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.None[web.SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[web.TranscriptPatchesEvent](),
		Activity:          mo.None[web.TaskActivity](),
	}
}

// drainActivity services output wakes without reading task metadata.
func (s *transcriptStream) drainActivity(ctx context.Context) error {
	if s.resetRejected || len(s.pending) != 0 {
		return nil
	}
	// The next pinned page covers any wake buffered since the last read.
	select {
	case <-s.activityWake:
		s.drainTask = true
	default:
	}
	if !s.drainTask {
		return nil
	}
	return s.readTask(ctx)
}

// readTask drains after the last delivered activity, never the execution revision.
func (s *transcriptStream) readTask(ctx context.Context) error {
	page, status, err := s.service.repo.ReadTaskActivity(ctx, s.task, s.cursor, historyPageSize, maxLiveCatchUpRows)
	if err != nil {
		return err
	}
	s.drainTask = page.More
	switch status {
	case TaskActivityGap:
		s.rejectTaskCursor()
		return nil
	case TaskActivityMissing:
		s.pending = append(s.pending, taskSignal(web.StreamEventTaskChanged))
		return nil
	case TaskActivityOK:
	}
	rows, attempts := projectTaskPage(page)
	s.queueToolCorrections(attempts)
	for i := range rows {
		// Pair projection and provenance before handling live-only references or display grants.
		row, fact := &rows[i], &page.Rows[i]
		s.cursor = row.Cursor
		if row.OutgoingChange.IsSome() {
			s.queueTaskActivity(row)
			continue
		}
		row.AttentionEligible = fact.ActiveManagedRoot && row.Kind == execution.EventKind(execution.Text) &&
			strings.TrimSpace(row.Chat.OrEmpty().Text) != ""
		setTaskToolAnchor(row, fact.ToolFirstCursor)
		s.service.prepareTaskActivityDisplay(s.task, fact.ManagedCWD, row)
		s.observeTaskTool(row)
		s.queueTaskActivity(row)
	}
	return nil
}

// rejectTaskCursor stops task reads without detaching fleet or deletion subscriptions.
func (s *transcriptStream) rejectTaskCursor() {
	s.resetRejected, s.drainTask = true, false
	s.activityWake = nil
	clear(s.observedTools)
	clear(s.failedTools)
	clear(s.pendingDiagnostics)
	s.pending = append(s.pending, taskSignal(web.StreamEventTaskReset))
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

// watchedTaskDigestSnapshot holds task metadata, checkout availability, and live overlays
// independently of timeline history.
type watchedTaskDigestSnapshot struct {
	BootID           string                             // Daemon identity at the start of the read.
	RegistryRev      int64                              // Registry revision at the start of the read.
	Task             TaskRow                            // Durable task row with UTC times and live chat fault overlay.
	Background       mo.Option[chat.BackgroundProgress] // Live active-turn background counters.
	StartupStatus    mo.Option[string]                  // Live ephemeral startup progress while status is Starting.
	CheckoutOrigins  []CheckoutOrigin                   // Sorted project origins driving checkout chat_count.
	WorktreeRemoved  bool                               // Whether the selected working directory is unavailable.
	CanRefreshModels bool                               // Whether the task detail view exposes on-demand model refresh.
	Sessions         []normalizedSessionBase            // Normalized child session summaries with live faults.
	Workflows        []RunRow                           // All workflow runs associated with the task.
}

// queueWatchedTask emits task_changed and arms activity draining when watched task state changed
// or a targeted task mutation signaled the watched root directly.
func (s *transcriptStream) queueWatchedTask(ctx context.Context) error {
	// Drain direct wakes before sampling so mutations observed during the read are captured.
	select {
	case <-s.taskWake:
		s.taskForced = true
	default:
	}
	if s.resetRejected {
		s.taskDirty, s.taskForced = false, false
		return nil
	}
	digest, cursor, err := s.watchedTaskDigest(ctx)
	if err != nil {
		// Leave taskDirty and taskForced armed so a frame keepalive deadline retries on next ReadNext.
		return err
	}
	s.taskDirty = false
	forced := s.taskForced
	s.taskForced = false
	next, found := digest.Get()
	if !found {
		s.lastTaskDigest = mo.None[[32]byte]()
		return nil
	}
	// Cursor-only commits still need live replay even when the metadata digest is unchanged.
	s.drainTask = s.drainTask || cursor > s.cursor
	if !forced {
		if prev, ok := s.lastTaskDigest.Get(); ok && prev == next {
			return nil
		}
	}
	s.lastTaskDigest = digest
	s.pending = append(s.pending, taskSignal(web.StreamEventTaskChanged))
	s.drainTask = true
	return nil
}

// watchedTaskDigest samples metadata and its separate replay watermark without reading timeline rows.
func (s *transcriptStream) watchedTaskDigest(ctx context.Context) (mo.Option[[32]byte], int64, error) {
	cut := s.service.source.FleetCut()
	faults := s.service.source.InspectLiveFaults()
	var record TaskRecord
	var origins []CheckoutOrigin
	var registry CheckoutRegistry
	var found bool
	err := s.service.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		var readErr error
		record, found, readErr = read.ReadTask(ctx, TaskRead{
			ID:     s.task,
			Faults: buildFaultOverrides(faults),
		})
		if readErr != nil || !found || record.Task.PhysicalCWD == "" {
			return readErr
		}
		registry, readErr = read.ReadCheckoutRegistry(
			ctx,
			projectid.Key(record.Task.GitCommonDir, record.Task.PhysicalCWD),
		)
		if readErr != nil {
			return readErr
		}
		origins, readErr = read.ReadCheckoutOrigins(ctx, record.Task.GitCommonDir, record.Task.PhysicalCWD)
		return readErr
	})
	if err != nil || !found {
		return mo.None[[32]byte](), 0, err
	}
	applyChatFault(&record.Task, s.service.source.ChatFaults())
	progress := s.service.activeBackground(record.Task.ID, record.Task.Chat)
	startupStatus := s.service.activeStartupStatus(record.Task.ID, record.Task.Chat)
	// Use the detail projection for control availability, without sampling peer task origins.
	var worktreeRemoved bool
	if record.Task.PhysicalCWD != "" {
		projection, inspectErr := s.service.inspectCheckouts(ctx, registry, []string{record.Task.PhysicalCWD})
		if inspectErr != nil {
			return mo.None[[32]byte](), 0, inspectErr
		}
		project, _ := projection.project(&record.Task)
		worktree, _, _ := projection.taskCheckout(project, CheckoutOrigin{
			PhysicalCWD: record.Task.PhysicalCWD,
			WorktreeID:  record.Task.WorktreeID,
		})
		worktreeRemoved = worktree.Removed
	}
	digest, err := computeTaskMetadataDigest(
		cut,
		record,
		progress,
		startupStatus,
		origins,
		taskSessionSummaries(record.Sessions, faults),
		worktreeRemoved,
		s.service.canRefreshChatModels(record),
	)
	return mo.TupleToOption(digest, err == nil), record.Task.Cursor, err
}

// computeTaskMetadataDigest hashes metadata independent of timeline output and read time zone.
func computeTaskMetadataDigest(
	cut FleetCut, record TaskRecord, progress mo.Option[chat.BackgroundProgress], startupStatus mo.Option[string],
	origins []CheckoutOrigin, sessions []web.SessionSummary, worktreeRemoved, canRefreshModels bool,
) ([32]byte, error) {
	task := record.Task
	task.CreatedAt = task.CreatedAt.UTC()
	if archived, ok := task.ArchivedAt.Get(); ok {
		task.ArchivedAt = mo.Some(archived.UTC())
	}
	// The caller has already checked the fault against the original persisted revision.
	task.Cursor = 0
	task.LatestActivityAt = time.Time{}
	if state, ok := task.Chat.Get(); ok {
		state.Version.Revision = 0
		task.Chat = mo.Some(state)
	}
	orderedOrigins := slices.Clone(origins)
	slices.SortFunc(orderedOrigins, compareCheckoutOrigins)
	snapshot := watchedTaskDigestSnapshot{
		BootID:           cut.BootID,
		RegistryRev:      cut.RegistryRev,
		Task:             task,
		Background:       progress,
		StartupStatus:    startupStatus,
		CheckoutOrigins:  orderedOrigins,
		WorktreeRemoved:  worktreeRemoved,
		CanRefreshModels: canRefreshModels,
		Sessions:         normalizeTaskSessions(sessions),
		Workflows:        record.Workflows,
	}
	encoded, err := json.Marshal(snapshot, json.Deterministic(true))
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(encoded), nil
}

// formatTaskDigest prefixes the digest with its producing daemon boot ID so the browser can
// distinguish mixed-boot handoffs from same-boot metadata changes without a separate wire field.
func formatTaskDigest(bootID string, digest [32]byte) string {
	return bootID + cutSeparator + hex.EncodeToString(digest[:])
}

// compareCheckoutOrigins orders project checkout origins deterministically for digest hashing.
func compareCheckoutOrigins(a, b CheckoutOrigin) int {
	if diff := cmp.Compare(a.PhysicalCWD, b.PhysicalCWD); diff != 0 {
		return diff
	}
	return cmp.Compare(a.WorktreeID.OrEmpty(), b.WorktreeID.OrEmpty())
}

// normalizeTaskSessions projects durable session summaries into shared deterministic digest values.
func normalizeTaskSessions(summaries []web.SessionSummary) []normalizedSessionBase {
	sessions := make([]normalizedSessionBase, len(summaries))
	for i := range summaries {
		sessions[i] = normalizeSessionBase(&summaries[i])
	}
	return sessions
}

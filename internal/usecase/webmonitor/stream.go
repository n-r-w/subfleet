package webmonitor

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"reflect"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// outcomesThrottleInterval bounds how often background text invalidates unread attention.
const outcomesThrottleInterval = 1500 * time.Millisecond

// transcriptStream drives one unified per-tab SSE connection with persistent trailing-edge throttling.
type transcriptStream struct {
	service    *Service // Owning webmonitor service used for repository reads and mapping.
	sessionCWD string   // Canonical working directory of the watched session for file links.

	sessionID             string                                 // Session ID; empty for fleet-only streams.
	hasSession            bool                                   // Reports whether session tracking is currently attached.
	task                  string                                 // Task ID; empty unless streaming a task.
	drainTask             bool                                   // Whether unread task activity pages remain.
	resetRejected         bool                                   // Stops replay until the client replaces its cursor.
	cursor                int64                                  // Last sent session sequence or task cursor.
	projector             transcript.Projector                   // Incremental transcript projector for watched sessions.
	historyWake           <-chan struct{}                        // Signal channel closed when new session events commit.
	releaseHistory        func()                                 // Cleanup callback releasing the history subscription.
	eventPage             []execution.HistoryEvent               // Buffered durable events waiting to be projected.
	verifiedActions       map[string]webcontroller.SessionAction // Last delivered action facts keyed by call ID.
	initialSummaryPending bool                                   // Defers initial session_updated until catch-up finishes.
	lastSummary           mo.Option[normalizedSessionSummary]    // Previous summary used to suppress duplicate updates.
	taskWake              <-chan struct{}                        // Direct task wake signaled by targeted task mutations.
	releaseTaskWake       func()                                 // Releases the direct task subscription.
	taskDirty             bool                                   // Retries task digest after a keepalive timeout.
	taskForced            bool                                   // Forces task_changed on direct task mutations.
	lastTaskDigest        mo.Option[[32]byte]                    // Last observed watched task snapshot digest.

	activityWake    <-chan struct{} // Signals output-only activity for the watched task.
	releaseActivity func()          // Releases the output subscription.
	outcomesWake    <-chan struct{} // Signals root text from tasks not watched by this stream.
	releaseOutcomes func()          // Releases the attention subscription.
	outcomesTimer   *time.Timer     // Non-sliding deadline for the current attention batch.

	deletionWake       <-chan struct{} // Signals a pending batch of deleted roots for this tab.
	takeDeleted        func() []string // Drains the subscription's deletion batch.
	releaseDeleted     func()          // Releases this tab's deletion subscription.
	changes            <-chan struct{} // Broadcast channel signaling fleet or task state changes.
	throttlePending    bool            // Reports whether a throttled fleet/session refresh is armed.
	throttleTimer      *time.Timer     // Trailing-edge timer coalescing rapid change signals.
	throttleInterval   time.Duration   // Coalescing delay applied to change broadcasts.
	workspaceRev       int64           // Last workspace revision observed by this stream.
	workspaceWake      <-chan struct{} // Signal for the next workspace revision.
	quotaRev           int64           // Last subscription quota revision observed by this stream.
	quotaWake          <-chan struct{} // Signal for the next subscription quota revision.
	quotaLast          bool            // Alternates quota wakes with task replay to avoid starvation.
	releaseQuotaClient func()          // Detaches this stream from quota polling on close or early error.

	feed     MonitorFeed // Optional cursor-free workspace feed.
	feedLast bool        // Gives durable and workspace events alternating priority when both are ready.

	pending []webcontroller.StreamEvent // Queued events ready to return before polling again.

	failedTools        map[int64]webcontroller.TaskActivity          // Failed native rows keyed by cursor.
	observedTools      map[managedToolKey]webcontroller.TaskActivity // Calls and results awaiting final correlation.
	pendingDiagnostics map[managedToolKey]webcontroller.TaskActivity // Journal failures awaiting final correlation.
}

var _ webcontroller.TranscriptStream = (*transcriptStream)(nil)

// OpenStream attaches one unified SSE stream to fleet changes and an optional watched session.
func (s *Service) OpenStream(
	ctx context.Context,
	req webcontroller.StreamRequest,
) (webcontroller.TranscriptStream, error) {
	var feed MonitorFeed
	if req.Monitor {
		if s.monitorFeed == nil {
			return nil, errors.New("workspace monitoring is unavailable")
		}
		var err error
		feed, err = s.monitorFeed.OpenFeed(ctx)
		if err != nil {
			return nil, err
		}
	}
	if req.MonitorOnly {
		return &monitorStream{feed: feed}, nil
	}
	deletionWake, takeDeleted, releaseDeleted := s.source.SubscribeDeletedTasks()
	workspaceRev, workspaceWake := s.workspaceState(feed != nil)
	var releaseQuotaClient func()
	if s.quotaClients != nil {
		releaseQuotaClient = s.quotaClients.AttachClient()
	}
	// Sample quota state after attaching so opening sync stays free of synchronous attach wakes;
	// the client reconciles initial quota once on stream_synced and receives all subsequent wakes.
	quotaRev, quotaWake := s.source.QuotaState()
	stream := &transcriptStream{
		service:               s,
		sessionID:             "",
		sessionCWD:            "",
		hasSession:            false,
		task:                  req.TaskID.OrEmpty(),
		drainTask:             req.TaskID.IsSome(),
		resetRejected:         false,
		failedTools:           nil,
		observedTools:         nil,
		pendingDiagnostics:    nil,
		cursor:                req.AfterSeq,
		projector:             transcript.Projector{},
		historyWake:           nil,
		releaseHistory:        nil,
		eventPage:             nil,
		verifiedActions:       make(map[string]webcontroller.SessionAction),
		initialSummaryPending: false,
		lastSummary:           mo.None[normalizedSessionSummary](),
		taskWake:              nil,
		releaseTaskWake:       nil,
		taskDirty:             false,
		taskForced:            false,
		lastTaskDigest:        mo.None[[32]byte](),
		activityWake:          nil,
		releaseActivity:       nil,
		outcomesWake:          nil,
		releaseOutcomes:       nil,
		outcomesTimer:         nil,
		deletionWake:          deletionWake,
		takeDeleted:           takeDeleted,
		releaseDeleted:        releaseDeleted,
		changes:               s.source.SubscribeChanges(),
		throttlePending:       false,
		throttleTimer:         nil,
		throttleInterval:      s.throttleInterval,
		workspaceRev:          workspaceRev,
		workspaceWake:         workspaceWake,
		quotaRev:              quotaRev,
		quotaWake:             quotaWake,
		quotaLast:             req.TaskID.IsSome(),
		releaseQuotaClient:    releaseQuotaClient,
		pending:               nil,
		feed:                  feed,
		feedLast:              false,
	}

	// Subscribe before sampling so intervening commits are either in the cut or signaled by a wake.
	stream.outcomesWake, stream.releaseOutcomes = s.source.SubscribeOutcomes(stream.task)
	if stream.task != "" {
		stream.taskWake, stream.releaseTaskWake = s.source.SubscribeHistory(stream.task)
		stream.activityWake, stream.releaseActivity = s.source.SubscribeTaskActivity(stream.task)
	}
	if err := stream.queueOpeningSync(ctx, req); err != nil {
		stream.Close()
		return nil, err
	}
	if stream.task != "" {
		return stream, nil
	}
	sessionID, hasTarget := req.SessionID.Get()
	if !hasTarget {
		return stream, nil
	}

	stream.sessionID = sessionID
	stream.historyWake, stream.releaseHistory = s.source.SubscribeHistory(sessionID)

	history, found, err := s.repo.ReadSessionHistory(ctx, sessionID)
	if err != nil {
		stream.Close()
		return nil, err
	}
	if !found {
		stream.detachSession()
		stream.pending = append(stream.pending, missingSessionEvent(sessionID))
		return stream, nil
	}

	// Session cursors do not encode which delegation actions a subscriber previously saw.
	stream.projector.SetVerifiedActions(nil)
	if replayErr := stream.replaySilently(ctx, req.AfterSeq); replayErr != nil {
		stream.Close()
		return nil, replayErr
	}

	stream.sessionCWD = history.Record.PhysicalCWD
	stream.queueActionPatches(&history, req.AfterSeq > 0)
	stream.hasSession = true
	stream.initialSummaryPending = true
	return stream, nil
}

// queueOpeningSync confirms the selected task and reconciles each supplied fleet-family cut.
func (s *transcriptStream) queueOpeningSync(ctx context.Context, req webcontroller.StreamRequest) error {
	source := s.service.source
	fleet, outcomes := source.FleetCut(), source.OutcomesCut()
	var taskSynced mo.Option[bool]
	var taskStatus TaskActivityStatus
	if s.task != "" {
		var err error
		_, taskStatus, err = s.service.repo.ReadTaskActivity(ctx, s.task, s.cursor, 0, maxLiveCatchUpRows)
		if err != nil {
			return err
		}
		taskSynced = mo.Some(false)
		s.drainTask = taskStatus == TaskActivityOK
	}
	if s.task != "" && taskStatus == TaskActivityOK {
		digest, _, err := s.watchedTaskDigest(ctx)
		if err != nil {
			return err
		}
		s.lastTaskDigest = digest
		value, found := digest.Get()
		taskSynced = mo.Some(
			found && req.TaskDigest.IsSome() && formatTaskDigest(fleet.BootID, value) == req.TaskDigest.OrEmpty(),
		)
	}
	synced := taskSignal(webcontroller.StreamEventStreamSynced)
	synced.Sync = mo.Some(webcontroller.StreamSync{
		BootID:     fleet.BootID,
		TaskSynced: taskSynced,
	})
	s.pending = append(s.pending, synced)
	fleetChanged, outcomesChanged, workspaceChanged := openingInvalidations(req, fleet, outcomes)
	// The opening workspace invalidation already covers the selected task.
	switch {
	case taskStatus == TaskActivityGap:
		s.rejectTaskCursor()
	case taskStatus == TaskActivityMissing, s.task != "" && !taskSynced.OrEmpty() && !workspaceChanged:
		s.pending = append(s.pending, taskSignal(webcontroller.StreamEventTaskChanged))
	}
	if fleetChanged {
		s.pending = append(s.pending, taskSignal(webcontroller.StreamEventFleetChanged))
	} else if outcomesChanged {
		s.pending = append(s.pending, taskSignal(webcontroller.StreamEventOutcomesChanged))
	}
	if workspaceChanged {
		// The invalidation covers revisions advanced during startup; keep the next wake for later changes.
		s.workspaceRev, s.workspaceWake = s.service.workspaceState(s.feed != nil)
		s.pending = append(s.pending, workspaceChangedEvent(s.workspaceRev))
	}
	return nil
}

// openingInvalidations compares only the continuity proofs supplied by the subscriber.
func openingInvalidations(
	req webcontroller.StreamRequest, fleet FleetCut, outcomes OutcomesCut,
) (fleetChanged, outcomesChanged, workspaceChanged bool) {
	if raw, supplied := req.FleetCut.Get(); supplied {
		cut, valid := ParseFleetCut(raw)
		unproven := !valid || cut.BootID != fleet.BootID
		fleetChanged = unproven || cut.FleetRev != fleet.FleetRev
		workspaceChanged = unproven || cut.RegistryRev != fleet.RegistryRev
	}
	if raw, supplied := req.OutcomesCut.Get(); supplied {
		cut, valid := ParseOutcomesCut(raw)
		outcomesChanged = !valid || cut != outcomes
		workspaceChanged = workspaceChanged || (valid && cut.BootID != outcomes.BootID)
	}
	return fleetChanged, outcomesChanged, workspaceChanged
}

// ReadNext returns the next queued, catch-up, live transcript, or throttled fleet/session event.
func (s *transcriptStream) ReadNext(ctx context.Context) (webcontroller.StreamEvent, error) {
	for {
		if err := ctx.Err(); err != nil {
			return webcontroller.StreamEvent{}, err
		}
		if ev, ready, err := s.nextInterleaved(ctx); ready || err != nil {
			return ev, err
		}
		if err := s.waitForWake(ctx); err != nil {
			return webcontroller.StreamEvent{}, err
		}
	}
}

// waitForWake preserves throttle state across keepalive deadlines and never refreshes summaries on a monitor wake.
func (s *transcriptStream) waitForWake(ctx context.Context) error {
	var feedWake <-chan struct{}
	if s.feed != nil {
		feedWake = s.feed.Wake()
	}
	outcomesWake, outcomesDue := s.outcomesChannels()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.activityWake:
		s.drainTask = !s.resetRejected
	case <-outcomesWake:
		s.outcomesTimer = time.NewTimer(outcomesThrottleInterval)
	case <-outcomesDue:
		s.pending = append(s.pending, s.finishOutcomesBatch())
	case _, open := <-feedWake:
		if !open {
			return io.EOF
		}
		s.feedLast = false
	case <-s.historyWake:
		// A journaled action can change visibility without adding a session event.
		return s.refreshSessionActions(ctx)
	case <-s.deletionWake:
		s.queueDeleted()
	case <-s.workspaceWake:
		return s.queueWorkspaceChange(ctx)
	case <-s.quotaWake:
		if ev, ok := s.advanceQuotaChange(); ok {
			s.pending = append(s.pending, ev)
		}
	case <-s.changes:
		s.startFleetThrottle()
	case <-s.throttleChannel():
		return s.handleThrottleFired(ctx)
	}
	return nil
}

// nextInterleaved gives both the replay lane and the cursor-free lane service under sustained load.
func (s *transcriptStream) nextInterleaved(ctx context.Context) (webcontroller.StreamEvent, bool, error) {
	if len(s.pending) > 0 && s.pending[0].Kind == webcontroller.StreamEventStreamSynced {
		return s.popPending(), true, nil
	}
	// Check deadlines even while replay or the monitor can return frames without waiting.
	outcomesWake, outcomesDue := s.outcomesChannels()
	select {
	case <-outcomesDue:
		return s.finishOutcomesBatch(), true, nil
	case <-outcomesWake:
		s.outcomesTimer = time.NewTimer(outcomesThrottleInterval)
	default:
	}
	// Sustained output can keep the stream out of waitForWake; metadata still needs its own deadline.
	if err := s.pollThrottle(ctx); err != nil {
		return webcontroller.StreamEvent{}, false, err
	}
	if ev, ready := s.tryQuotaChange(true); ready {
		return ev, true, nil
	}
	if ev, ready := s.tryMonitorFeed(true); ready {
		return ev, true, nil
	}
	wasPending := len(s.pending) > 0
	if ev, ready, err := s.nextReady(ctx); ready || err != nil {
		s.feedLast = false
		if !wasPending {
			s.quotaLast = false
		}
		return ev, ready, err
	}
	if ev, ready := s.tryQuotaChange(false); ready {
		s.feedLast = false
		return ev, true, nil
	}
	if ev, ready := s.tryMonitorFeed(false); ready {
		return ev, true, nil
	}
	return webcontroller.StreamEvent{}, false, nil
}

// tryMonitorFeed pulls one cursor-free monitor event while alternating with durable replay.
func (s *transcriptStream) tryMonitorFeed(respectTurn bool) (webcontroller.StreamEvent, bool) {
	if s.feed == nil || (respectTurn && s.feedLast) {
		return webcontroller.StreamEvent{}, false
	}
	ev, ready := s.feed.TryNext()
	if !ready {
		return webcontroller.StreamEvent{}, false
	}
	s.feedLast = true
	return ev, true
}

// tryQuotaChange delivers a ready quota_changed wake when no ordered pending frames are ahead of it.
func (s *transcriptStream) tryQuotaChange(respectTurn bool) (webcontroller.StreamEvent, bool) {
	if len(s.pending) > 0 || (respectTurn && s.quotaLast) {
		return webcontroller.StreamEvent{}, false
	}
	ev, ready := s.pollQuotaChange()
	if !ready {
		return webcontroller.StreamEvent{}, false
	}
	s.quotaLast = true
	return ev, true
}

// workspaceState excludes checkout-local Git changes when the dedicated monitor feed is active.
func (s *Service) workspaceState(monitored bool) (revision int64, wake <-chan struct{}) {
	if monitored {
		return s.source.RegistryState()
	}
	return s.source.WorkspaceState()
}

// queueWorkspaceChange invalidates the workspace and refreshes the summary of an idle watched session.
func (s *transcriptStream) queueWorkspaceChange(ctx context.Context) error {
	rev, wake := s.service.workspaceState(s.feed != nil)
	if rev <= s.workspaceRev {
		s.workspaceWake = wake
		return nil
	}
	var sessionEvent mo.Option[webcontroller.StreamEvent]
	if s.hasSession {
		// Force summary emission so global memory.enabled toggles reach controller projection
		// even when the durable SessionSummary compares equal.
		ev, changed, err := s.refreshWatchedSession(ctx, true)
		if err != nil {
			return err
		}
		if changed {
			sessionEvent = mo.Some(ev)
		}
	}
	// Commit revision and wake only after a successful watched refresh so a timed-out read retries cleanly.
	s.workspaceRev = rev
	s.workspaceWake = wake
	s.pending = append(s.pending, workspaceChangedEvent(rev))
	if ev, ok := sessionEvent.Get(); ok {
		s.pending = append(s.pending, ev)
	}
	return nil
}

// workspaceChangedEvent carries the current revision for workspace invalidations.
func workspaceChangedEvent(rev int64) webcontroller.StreamEvent {
	event := taskSignal(webcontroller.StreamEventWorkspaceChanged)
	event.WorkspaceRev = mo.Some(rev)
	return event
}

// pollThrottle checks fleet metadata changes and throttle deadlines without blocking busy delivery.
func (s *transcriptStream) pollThrottle(ctx context.Context) error {
	select {
	case <-s.changes:
		s.startFleetThrottle()
	case <-s.throttleChannel():
		return s.handleThrottleFired(ctx)
	default:
	}
	return nil
}

// pollQuotaChange checks subscription quota invalidations without blocking busy delivery.
func (s *transcriptStream) pollQuotaChange() (webcontroller.StreamEvent, bool) {
	select {
	case <-s.quotaWake:
		return s.advanceQuotaChange()
	default:
		return webcontroller.StreamEvent{}, false
	}
}

// advanceQuotaChange samples the latest quota revision and returns an event when it advanced.
func (s *transcriptStream) advanceQuotaChange() (webcontroller.StreamEvent, bool) {
	rev, wake := s.service.source.QuotaState()
	s.quotaWake = wake
	if rev <= s.quotaRev {
		return webcontroller.StreamEvent{}, false
	}
	s.quotaRev = rev
	return quotaChangedEvent(rev), true
}

// quotaChangedEvent carries the current revision for subscription quota invalidations.
func quotaChangedEvent(rev int64) webcontroller.StreamEvent {
	event := taskSignal(webcontroller.StreamEventQuotaChanged)
	event.QuotaRev = mo.Some(rev)
	return event
}

// nextReady prioritizes queued output and durable history over waiting for notifications.
func (s *transcriptStream) nextReady(ctx context.Context) (webcontroller.StreamEvent, bool, error) {
	// Let the opening frames and any page already queued finish before polling independent changes.
	if len(s.pending) == 0 {
		select {
		case <-s.workspaceWake:
			if err := s.queueWorkspaceChange(ctx); err != nil {
				return webcontroller.StreamEvent{}, false, err
			}
		default:
		}
		select {
		case <-s.deletionWake:
			s.queueDeleted()
		default:
		}
	}
	if s.taskDirty {
		if err := s.queueWatchedTask(ctx); err != nil {
			return webcontroller.StreamEvent{}, false, err
		}
	}
	if err := s.drainActivity(ctx); err != nil {
		return webcontroller.StreamEvent{}, false, err
	}
	if len(s.pending) > 0 {
		return s.popPending(), true, nil
	}
	if s.hasSession {
		return s.nextTranscriptOrInitialSummary(ctx)
	}
	return webcontroller.StreamEvent{}, false, nil
}

// queueDeleted stages the lossless deletion batch independently of fleet throttling.
func (s *transcriptStream) queueDeleted() {
	if ids := s.takeDeleted(); len(ids) != 0 {
		event := taskSignal(webcontroller.StreamEventTasksDeleted)
		event.DeletedTaskIDs = ids
		s.pending = append(s.pending, event)
	}
}

// startFleetThrottle coalesces metadata commits until the current deadline.
func (s *transcriptStream) startFleetThrottle() {
	s.changes = nil
	s.throttlePending = true
	if s.throttleTimer == nil {
		s.throttleTimer = time.NewTimer(s.throttleInterval)
	} else {
		s.throttleTimer.Reset(s.throttleInterval)
	}
}

// throttleChannel returns the armed throttle timer channel, or nil when idle.
func (s *transcriptStream) throttleChannel() <-chan time.Time {
	if s.throttlePending && s.throttleTimer != nil {
		return s.throttleTimer.C
	}
	return nil
}

// outcomesChannels listens for a new batch only when no attention deadline is armed.
func (s *transcriptStream) outcomesChannels() (wake <-chan struct{}, due <-chan time.Time) {
	if s.outcomesTimer != nil {
		return nil, s.outcomesTimer.C
	}
	return s.outcomesWake, nil
}

// finishOutcomesBatch folds any buffered wake into the invalidation about to be sent.
func (s *transcriptStream) finishOutcomesBatch() webcontroller.StreamEvent {
	s.outcomesTimer = nil
	select {
	case <-s.outcomesWake:
	default:
	}
	return taskSignal(webcontroller.StreamEventOutcomesChanged)
}

// Close releases live subscriptions and stops any armed throttle timer.
func (s *transcriptStream) Close() {
	if s.feed != nil {
		s.feed.Close()
		s.feed = nil
	}
	if s.releaseDeleted != nil {
		s.releaseDeleted()
		s.releaseDeleted = nil
	}
	s.taskWake = nil
	if s.releaseTaskWake != nil {
		s.releaseTaskWake()
		s.releaseTaskWake = nil
	}
	s.activityWake = nil
	if s.releaseActivity != nil {
		s.releaseActivity()
		s.releaseActivity = nil
	}
	s.outcomesWake = nil
	if s.releaseOutcomes != nil {
		s.releaseOutcomes()
		s.releaseOutcomes = nil
	}
	if s.outcomesTimer != nil {
		s.outcomesTimer.Stop()
		s.outcomesTimer = nil
	}
	if s.throttleTimer != nil {
		s.throttleTimer.Stop()
	}
	s.quotaWake = nil
	if s.releaseQuotaClient != nil {
		s.releaseQuotaClient()
		s.releaseQuotaClient = nil
	}
	s.detachSession()
}

// detachSession clears watched-session state and releases its history subscription.
func (s *transcriptStream) detachSession() {
	s.hasSession = false
	s.historyWake = nil
	if s.releaseHistory != nil {
		s.releaseHistory()
		s.releaseHistory = nil
	}
}

// popPending removes and returns the oldest queued stream event.
func (s *transcriptStream) popPending() webcontroller.StreamEvent {
	ev := s.pending[0]
	s.pending[0] = webcontroller.StreamEvent{}
	s.pending = s.pending[1:]
	return ev
}

// replaySilently advances the projector through events up to upper without emitting patches.
func (s *transcriptStream) replaySilently(ctx context.Context, upper int64) error {
	after := int64(0)
	for after < upper {
		page, err := s.service.repo.ReadWebEventPage(ctx, WebEventQuery{
			ID:    s.sessionID,
			After: after,
			Upper: upper,
			Limit: historyPageSize,
		})
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for i := range page {
			s.projector.Apply(page[i])
			after = page[i].Seq
		}
	}
	return nil
}

// nextTranscriptOrInitialSummary drains pending transcript patches before emitting the initial session summary.
func (s *transcriptStream) nextTranscriptOrInitialSummary(
	ctx context.Context,
) (webcontroller.StreamEvent, bool, error) {
	for {
		if len(s.eventPage) == 0 {
			page, err := s.service.repo.ReadWebEventPage(ctx, WebEventQuery{
				ID:    s.sessionID,
				After: s.cursor,
				Upper: math.MaxInt64,
				Limit: historyPageSize,
			})
			if err != nil {
				return webcontroller.StreamEvent{}, false, err
			}
			s.eventPage = page
		}

		if len(s.eventPage) == 0 {
			break
		}

		ev := s.eventPage[0]
		s.eventPage[0] = execution.HistoryEvent{}
		s.eventPage = s.eventPage[1:]
		s.cursor = ev.Seq

		applied := s.projector.Apply(ev)
		if len(applied.Patches) == 0 && !applied.RolesChanged {
			continue
		}

		var roles map[string]string
		if applied.RolesChanged {
			roles = maps.Clone(s.projector.SubagentRoles())
		}
		return webcontroller.StreamEvent{
			Monitor:          mo.None[webcontroller.MonitorEvent](),
			Activity:         mo.None[webcontroller.TaskActivity](),
			Kind:             webcontroller.StreamEventTranscriptPatches,
			DeletedTaskIDs:   nil,
			Sync:             mo.None[webcontroller.StreamSync](),
			WorkspaceRev:     mo.None[int64](),
			QuotaRev:         mo.None[int64](),
			Session:          mo.None[webcontroller.SessionDetail](),
			MissingSessionID: "",
			TranscriptPatches: mo.Some(webcontroller.TranscriptPatchesEvent{
				Seq:           ev.Seq,
				Patches:       s.service.mapTranscriptPatches(applied.Patches, s.sessionID, s.sessionCWD),
				Actions:       nil,
				SubagentRoles: roles,
			}),
		}, true, nil
	}

	if !s.initialSummaryPending {
		return webcontroller.StreamEvent{}, false, nil
	}
	s.initialSummaryPending = false

	ev, changed, err := s.refreshWatchedSession(ctx, false)
	if err != nil {
		return webcontroller.StreamEvent{}, false, err
	}
	if !changed {
		return webcontroller.StreamEvent{}, false, nil
	}
	return ev, true, nil
}

// handleThrottleFired re-subscribes to changes and queues fleet, task, and changed session updates.
func (s *transcriptStream) handleThrottleFired(ctx context.Context) error {
	s.throttlePending = false
	// Re-subscribe BEFORE reading state so changes occurring during read close the new channel.
	s.changes = s.service.source.SubscribeChanges()
	s.pending = append(s.pending, taskSignal(webcontroller.StreamEventFleetChanged))

	if s.task != "" {
		s.taskDirty = true
		if err := s.queueWatchedTask(ctx); err != nil {
			return err
		}
	}
	return s.queueWatchedSession(ctx)
}

// queueWatchedSession appends updated metadata when the watched session changes.
func (s *transcriptStream) queueWatchedSession(ctx context.Context) error {
	if !s.hasSession {
		return nil
	}
	ev, changed, err := s.refreshWatchedSession(ctx, false)
	if err != nil {
		return err
	}
	if changed {
		s.pending = append(s.pending, ev)
	}
	return nil
}

// refreshSessionActions catches up verified actions before applying newly committed observations.
func (s *transcriptStream) refreshSessionActions(ctx context.Context) error {
	history, found, err := s.service.repo.ReadSessionHistory(ctx, s.sessionID)
	if err == nil && found {
		s.queueActionPatches(&history, false)
	}
	return err
}

// queueActionPatches emits verified action upserts with any native visibility corrections at the same cursor.
func (s *transcriptStream) queueActionPatches(history *SessionHistory, resumed bool) {
	patches := s.projector.SetVerifiedActions(history.Actions)
	if resumed {
		patches = s.replayedDelegationPatches()
	}
	actions := sessionActions(history)
	var changed []webcontroller.SessionAction
	for i := range actions {
		action := &actions[i]
		id := action.Action.ID
		if previous, found := s.verifiedActions[id]; !found || !reflect.DeepEqual(&previous, action) {
			s.verifiedActions[id] = *action
			changed = append(changed, *action)
		}
	}
	if len(patches) == 0 && len(changed) == 0 {
		return
	}
	event := taskSignal(webcontroller.StreamEventTranscriptPatches)
	event.TranscriptPatches = mo.Some(webcontroller.TranscriptPatchesEvent{
		Seq:           s.cursor,
		Patches:       s.service.mapTranscriptPatches(patches, s.sessionID, s.sessionCWD),
		Actions:       changed,
		SubagentRoles: nil,
	})
	s.pending = append(s.pending, event)
}

// replayedDelegationPatches reconciles both newly hidden rows and rows whose previous match moved.
func (s *transcriptStream) replayedDelegationPatches() []transcript.Patch {
	var patches []transcript.Patch
	entries := s.projector.Entries()
	for i := range entries {
		entry := &entries[i]
		if subfleetmcp.IsVerifiedDelegation(entry.ToolServer, entry.ToolName) {
			patches = append(patches, transcript.Patch{
				Op:    transcript.PatchUpdate,
				Entry: *entry,
			})
		}
	}
	return patches
}

// refreshWatchedSession updates verified actions and reports changes to the watched summary.
// When force is true, it emits the updated summary even if the durable snapshot compares equal.
func (s *transcriptStream) refreshWatchedSession(
	ctx context.Context,
	force bool,
) (webcontroller.StreamEvent, bool, error) {
	history, found, err := s.service.repo.ReadSessionHistory(ctx, s.sessionID)
	if err != nil {
		return webcontroller.StreamEvent{}, false, err
	}
	if !found {
		s.detachSession()
		return missingSessionEvent(s.sessionID), true, nil
	}

	s.queueActionPatches(&history, false)
	detail, _ := s.service.sessionDetail(ctx, &history.Record)
	summary := normalizeSessionSummary(&detail)
	if !force {
		if prev, ok := s.lastSummary.Get(); ok && prev == summary {
			return webcontroller.StreamEvent{}, false, nil
		}
	}
	s.lastSummary = mo.Some(summary)

	return webcontroller.StreamEvent{
		Monitor:           mo.None[webcontroller.MonitorEvent](),
		Activity:          mo.None[webcontroller.TaskActivity](),
		Kind:              webcontroller.StreamEventSessionUpdated,
		DeletedTaskIDs:    nil,
		Sync:              mo.None[webcontroller.StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.Some(detail),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[webcontroller.TranscriptPatchesEvent](),
	}, true, nil
}

// missingSessionEvent constructs a terminal notification indicating the watched session no longer exists.
func missingSessionEvent(sessionID string) webcontroller.StreamEvent {
	return webcontroller.StreamEvent{
		Monitor:           mo.None[webcontroller.MonitorEvent](),
		Activity:          mo.None[webcontroller.TaskActivity](),
		Kind:              webcontroller.StreamEventSessionMissing,
		DeletedTaskIDs:    nil,
		Sync:              mo.None[webcontroller.StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.None[webcontroller.SessionDetail](),
		MissingSessionID:  sessionID,
		TranscriptPatches: mo.None[webcontroller.TranscriptPatchesEvent](),
	}
}

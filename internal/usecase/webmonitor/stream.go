package webmonitor

import (
	"cmp"
	"context"
	"maps"
	"math"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

// transcriptStream drives one unified per-tab SSE connection with persistent trailing-edge throttling.
type transcriptStream struct {
	service    *Service
	sessionCWD string

	sessionID             string
	hasSession            bool
	task                  string
	drainTask             bool
	cursor                int64
	projector             transcript.Projector
	historyWake           <-chan struct{}
	releaseHistory        func()
	eventPage             []execution.HistoryEvent
	initialSummaryPending bool
	lastSummary           mo.Option[normalizedSessionSummary]

	changes          <-chan struct{}
	throttlePending  bool
	throttleTimer    *time.Timer
	throttleInterval time.Duration
	fleetRev         int64

	pending []webcontroller.StreamEvent
}

var _ webcontroller.TranscriptStream = (*transcriptStream)(nil)

// OpenStream attaches one unified SSE stream to fleet changes and an optional watched session.
func (s *Service) OpenStream(
	ctx context.Context,
	req webcontroller.StreamRequest,
) (webcontroller.TranscriptStream, error) {
	stream := &transcriptStream{
		service:               s,
		sessionID:             "",
		sessionCWD:            "",
		hasSession:            false,
		task:                  req.TaskID.OrEmpty(),
		drainTask:             req.TaskID.IsSome(),
		cursor:                req.AfterSeq,
		projector:             transcript.Projector{},
		historyWake:           nil,
		releaseHistory:        nil,
		eventPage:             nil,
		initialSummaryPending: false,
		lastSummary:           mo.None[normalizedSessionSummary](),
		changes:               s.source.SubscribeChanges(),
		throttlePending:       false,
		throttleTimer:         nil,
		throttleInterval:      s.throttleInterval,
		fleetRev:              0,
		pending:               nil,
	}

	if stream.task != "" {
		stream.pending = append(
			stream.pending,
			taskSignal(webcontroller.StreamEventTaskChanged),
			taskSignal(webcontroller.StreamEventFleetChanged),
		)
		return stream, nil
	}
	sessionID, hasTarget := req.SessionID.Get()
	if !hasTarget {
		return stream, nil
	}

	stream.sessionID = sessionID
	stream.historyWake, stream.releaseHistory = s.source.SubscribeHistory(sessionID)

	record, found, err := s.repo.GetWebSession(ctx, sessionID)
	if err != nil {
		stream.Close()
		return nil, err
	}
	if !found {
		stream.detachSession()
		stream.pending = append(stream.pending, missingSessionEvent(sessionID))
		return stream, nil
	}

	stream.projector.VerifiedAfter(record.LegacyToolSeq)
	if replayErr := stream.replaySilently(ctx, req.AfterSeq); replayErr != nil {
		stream.Close()
		return nil, replayErr
	}

	stream.sessionCWD = cmp.Or(record.CWD, record.PhysicalCWD)
	stream.hasSession = true
	stream.initialSummaryPending = true
	return stream, nil
}

// ReadNext returns the next queued, catch-up, live transcript, or throttled fleet/session event.
func (s *transcriptStream) ReadNext(ctx context.Context) (webcontroller.StreamEvent, error) {
	for {
		if err := ctx.Err(); err != nil {
			return webcontroller.StreamEvent{}, err
		}
		if err := s.drainActivity(ctx); err != nil {
			return webcontroller.StreamEvent{}, err
		}
		if len(s.pending) > 0 {
			return s.popPending(), nil
		}
		if s.hasSession {
			ev, ready, err := s.nextTranscriptOrInitialSummary(ctx)
			if err != nil {
				return webcontroller.StreamEvent{}, err
			}
			if ready {
				return ev, nil
			}
		}

		timerCh := s.throttleChannel()

		select {
		case <-ctx.Done():
			// Preserve throttlePending and throttleTimer across per-call keepalive timeouts.
			return webcontroller.StreamEvent{}, ctx.Err()

		case <-s.historyWake:
			// Loop to drain newly committed session events without disturbing throttle state.

		case <-s.changes:
			s.changes = nil
			s.throttlePending = true
			if s.throttleTimer == nil {
				s.throttleTimer = time.NewTimer(s.throttleInterval)
			} else {
				s.throttleTimer.Reset(s.throttleInterval)
			}

		case <-timerCh:
			if err := s.handleThrottleFired(ctx); err != nil {
				return webcontroller.StreamEvent{}, err
			}
		}
	}
}

func (s *transcriptStream) throttleChannel() <-chan time.Time {
	if s.throttlePending && s.throttleTimer != nil {
		return s.throttleTimer.C
	}
	return nil
}

// Close releases the history subscription and stops any armed throttle timer.
func (s *transcriptStream) Close() {
	if s.throttleTimer != nil {
		s.throttleTimer.Stop()
	}
	s.detachSession()
}

func (s *transcriptStream) detachSession() {
	s.hasSession = false
	s.historyWake = nil
	if s.releaseHistory != nil {
		s.releaseHistory()
		s.releaseHistory = nil
	}
}

func (s *transcriptStream) popPending() webcontroller.StreamEvent {
	ev := s.pending[0]
	s.pending[0] = webcontroller.StreamEvent{}
	s.pending = s.pending[1:]
	return ev
}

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
			Activity:         mo.None[webcontroller.TaskActivity](),
			Kind:             webcontroller.StreamEventTranscriptPatches,
			FleetRev:         0,
			Session:          mo.None[webcontroller.SessionDetail](),
			MissingSessionID: "",
			TranscriptPatches: mo.Some(webcontroller.TranscriptPatchesEvent{
				Seq:           ev.Seq,
				Patches:       s.service.mapTranscriptPatches(applied.Patches, s.sessionID, s.sessionCWD),
				SubagentRoles: roles,
			}),
		}, true, nil
	}

	if !s.initialSummaryPending {
		return webcontroller.StreamEvent{}, false, nil
	}
	s.initialSummaryPending = false

	ev, changed, err := s.refreshWatchedSession(ctx)
	if err != nil {
		return webcontroller.StreamEvent{}, false, err
	}
	if !changed {
		return webcontroller.StreamEvent{}, false, nil
	}
	return ev, true, nil
}

func (s *transcriptStream) handleThrottleFired(ctx context.Context) error {
	s.throttlePending = false
	// Re-subscribe BEFORE reading state so changes occurring during read close the new channel.
	s.changes = s.service.source.SubscribeChanges()
	s.fleetRev++

	s.pending = append(s.pending, webcontroller.StreamEvent{
		Activity:          mo.None[webcontroller.TaskActivity](),
		Kind:              webcontroller.StreamEventFleetChanged,
		FleetRev:          s.fleetRev,
		Session:           mo.None[webcontroller.SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[webcontroller.TranscriptPatchesEvent](),
	})

	if s.task != "" {
		s.pending = append(s.pending, taskSignal(webcontroller.StreamEventTaskChanged))
		s.drainTask = true
	}
	if !s.hasSession {
		return nil
	}
	ev, changed, err := s.refreshWatchedSession(ctx)
	if err != nil {
		return err
	}
	if changed {
		s.pending = append(s.pending, ev)
	}
	return nil
}

func (s *transcriptStream) refreshWatchedSession(ctx context.Context) (webcontroller.StreamEvent, bool, error) {
	detail, _, found, err := s.service.loadSessionDetail(ctx, s.sessionID)
	if err != nil {
		return webcontroller.StreamEvent{}, false, err
	}
	if !found {
		s.detachSession()
		return missingSessionEvent(s.sessionID), true, nil
	}

	summary := normalizeSessionSummary(&detail)
	if prev, ok := s.lastSummary.Get(); ok && prev == summary {
		return webcontroller.StreamEvent{}, false, nil
	}
	s.lastSummary = mo.Some(summary)

	return webcontroller.StreamEvent{
		Activity:          mo.None[webcontroller.TaskActivity](),
		Kind:              webcontroller.StreamEventSessionUpdated,
		FleetRev:          0,
		Session:           mo.Some(detail),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[webcontroller.TranscriptPatchesEvent](),
	}, true, nil
}

func missingSessionEvent(sessionID string) webcontroller.StreamEvent {
	return webcontroller.StreamEvent{
		Activity:          mo.None[webcontroller.TaskActivity](),
		Kind:              webcontroller.StreamEventSessionMissing,
		FleetRev:          0,
		Session:           mo.None[webcontroller.SessionDetail](),
		MissingSessionID:  sessionID,
		TranscriptPatches: mo.None[webcontroller.TranscriptPatchesEvent](),
	}
}

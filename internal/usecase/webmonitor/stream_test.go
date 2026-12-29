//go:build !integration

package webmonitor

import (
	"context"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestOpenStreamFleetOnlyEmitsThrottledFleetChanged checks fleet-only streams with no watched session.
func TestOpenStreamFleetOnlyEmitsThrottledFleetChanged(t *testing.T) {
	t.Parallel()
	// Arrange a fleet-only stream without any session attachment.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	workspaceWake := make(chan struct{})
	gomock.InOrder(
		source.EXPECT().WorkspaceState().Return(int64(11), workspaceWake),
		source.EXPECT().WorkspaceState().Return(int64(12), make(chan struct{})),
	)

	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().SubscribeChanges().Return(changes2)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	// Act by opening a fleet-only stream and firing changes1.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskID:      mo.None[string](),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	close(workspaceWake)
	readCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	workspaceEvent, err := stream.ReadNext(readCtx)

	// Assert workspace wakes independently, without a fleet update.
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventWorkspaceChanged, workspaceEvent.Kind)
	require.Equal(t, mo.Some(int64(12)), workspaceEvent.WorkspaceRev)

	// Act by firing the independent fleet signal.
	close(changes1)
	ev, err := stream.ReadNext(readCtx)

	// Assert fleet_changed arrives with rev=1.
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, ev.Kind)
	require.Equal(t, int64(1), ev.FleetRev)
}

// TestOpenStreamMissingSessionEmitsMissingAndKeepsFleetLive checks SCN.08 behavior on /api/v1/web/stream.
func TestOpenStreamMissingSessionEmitsMissingAndKeepsFleetLive(t *testing.T) {
	t.Parallel()
	// Arrange a stream attached to a nonexistent session while fleet changes still fire.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().WorkspaceState().Return(int64(0), nil)

	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	released := false
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().SubscribeHistory("sf-gone").Return(make(chan struct{}, 1), func() { released = true })
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-gone").Return(SessionHistory{}, false, nil)
	source.EXPECT().SubscribeChanges().Return(changes2)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	// Act by opening the stream, reading session_missing, then closing changes1 to trigger fleet_changed.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-gone"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	ev1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	close(changes1)
	ev2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert history subscription was released immediately, session_missing arrived first, and fleet_changed works.
	require.True(t, released)
	require.Equal(t, webcontroller.StreamEventSessionMissing, ev1.Kind)
	require.Equal(t, "sf-gone", ev1.MissingSessionID)
	require.Equal(t, webcontroller.StreamEventFleetChanged, ev2.Kind)
	require.Equal(t, int64(1), ev2.FleetRev)
}

// TestOpenStreamCatchUpBeforeInitialSummaryAndPersistentThrottle verifies catch-up ordering, persistent throttle,
// and uncomparable FailureError comparison without panic.
func TestOpenStreamCatchUpBeforeInitialSummaryAndPersistentThrottle(t *testing.T) {
	t.Parallel()

	t.Run("cwd", func(t *testing.T) {
		t.Parallel()

		testStreamCatchUp(t, "report.md", "/repos/demo/report.md")
	})
	t.Run("home", func(t *testing.T) {
		t.Parallel()

		testStreamCatchUp(t, "~/report.md", "/injected/report.md")
	})
}

func testStreamCatchUp(t *testing.T, path, wantPath string) {
	t.Helper()

	// Arrange a valid session at after_seq=1 with a catch-up event at seq=2, followed by a live fault update.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	workspaceWake := make(chan struct{})
	source.EXPECT().WorkspaceState().Return(int64(0), workspaceWake)

	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	baseRec := newTestSessionRecord("sf-live", "loc-live", 2, now)

	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	changes3 := make(chan struct{})
	historyWake := make(chan struct{}, 1)
	released := false

	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().SubscribeHistory("sf-live").Return(historyWake, func() { released = true })
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-live").Return(SessionHistory{
		Record:        baseRec,
		Cursor:        0,
		Positions:     nil,
		Actions:       nil,
		WaitResponses: nil,
	}, true, nil)

	// Silent replay of 1..1.
	repo.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-live",
		After: 0,
		Upper: 1,
		Limit: historyPageSize,
	}).Return([]execution.HistoryEvent{
		{
			SessionID:    "sf-live",
			Seq:          1,
			PromptNumber: 1,
			Kind:         execution.TurnAccepted,
			CreatedAt:    now,
			Facts: makeHistoryFacts(
				mo.Some("initial prompt"), mo.None[execution.OutputKind](),
				mo.None[string](), mo.None[string](), mo.None[string](), nil,
			),
		},
	}, nil)

	// Catch-up read > 1 returns seq 2.
	repo.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-live",
		After: 1,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}).Return([]execution.HistoryEvent{
		{
			SessionID:    "sf-live",
			Seq:          2,
			PromptNumber: 1,
			Kind:         execution.Output,
			CreatedAt:    now.Add(time.Second),
			Facts: makeHistoryFacts(
				mo.None[string](),
				mo.Some(execution.ToolCall),
				mo.None[string](),
				mo.Some("read"),
				mo.Some("tc"),
				map[string]any{"path": path, "orchestrator_token": "hidden"},
			),
		},
	}, nil)

	// Subsequent reads > 2 return empty until seq 3 is committed, then deliver seq 3.
	var seq3Committed atomic.Bool
	repo.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-live",
		After: 2,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}).DoAndReturn(func(_ context.Context, _ WebEventQuery) ([]execution.HistoryEvent, error) {
		if !seq3Committed.Load() {
			return nil, nil
		}
		return []execution.HistoryEvent{
			{
				SessionID:    "sf-live",
				Seq:          3,
				PromptNumber: 1,
				Kind:         execution.Output,
				CreatedAt:    now.Add(2 * time.Second),
				Facts: makeHistoryFacts(
					mo.None[string](), mo.Some(execution.ToolResult),
					mo.Some("ok"), mo.Some("read"), mo.Some("tc"), nil,
				),
			},
		}, nil
	}).AnyTimes()
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-live").Return(SessionHistory{
		Record:        baseRec,
		Cursor:        0,
		Positions:     nil,
		Actions:       nil,
		WaitResponses: nil,
	}, true, nil)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{})

	// After seq 3, ReadNext reads empty page before waiting for throttle timer.
	repo.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-live",
		After: 3,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}).Return(nil, nil).AnyTimes()

	// Throttle fires #1: re-subscribes changes2 BEFORE reading state, detects uncomparable fault -> session_updated.
	faultRec := baseRec
	faultRec.View.LastSeq = 3
	faultRec.View.Version.Revision = 3
	faultView := makeSessionView(
		"sf-live", "", "", "", execution.Error, 3, false,
		mo.Some(execution.Failed), mo.None[string](), mo.Some(execution.FailureError{
			Code:           "storage_error",
			Cause:          uncomparableError{tags: []string{"disk"}},
			Uncertain:      true,
			MayHaveEffects: false,
		}),
	)
	gomock.InOrder(
		source.EXPECT().SubscribeChanges().Return(changes2),
		repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-live").Return(SessionHistory{
			Record:        faultRec,
			Cursor:        0,
			Positions:     nil,
			Actions:       nil,
			WaitResponses: nil,
		}, true, nil),
		source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{"sf-live": faultView}),
		// Throttle fires #2: state unchanged -> fleet_changed ONLY, no duplicate session_updated!
		source.EXPECT().SubscribeChanges().Return(changes3),
		repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-live").Return(SessionHistory{
			Record:        faultRec,
			Cursor:        0,
			Positions:     nil,
			Actions:       nil,
			WaitResponses: nil,
		}, true, nil),
		source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{"sf-live": faultView}),
	)

	grants := NewMockFileGrantIssuer(ctrl)
	grants.EXPECT().IssueGrant(sessionOrigin("sf-live"), wantPath).Return("live").Times(2)
	svc := New(repo, source, nil, grants, "/injected", mo.None[string](), nil, nil, nil)
	svc.throttleInterval = 40 * time.Millisecond

	// Act: open stream, verify catch-up precedes initial session_updated, test throttle survival across timeout + wake.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-live"),
		AfterSeq:    1,
	})
	require.NoError(t, err)

	// 1. Catch-up transcript_patches (seq 2) MUST precede initial session_updated.
	evCatchUp, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventTranscriptPatches, evCatchUp.Kind)
	require.Equal(t, int64(2), evCatchUp.TranscriptPatches.MustGet().Seq)
	require.Len(t, evCatchUp.TranscriptPatches.MustGet().Patches, 1)
	require.Equal(t, 1, evCatchUp.TranscriptPatches.MustGet().Patches[0].Entry.Index)

	// 2. Initial session_updated.
	evInitSummary, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, evInitSummary.Kind)
	require.Equal(t, execution.Running, evInitSummary.Session.MustGet().Summary.Status)

	// 3. Close changes1 to arm throttle timer, then trigger an intervening keepalive timeout AND historyWake!
	close(changes1)
	timeoutCtx, cancelTimeout := context.WithTimeout(t.Context(), 10*time.Millisecond)
	_, timeoutErr := stream.ReadNext(timeoutCtx)
	cancelTimeout()
	require.ErrorIs(t, timeoutErr, context.DeadlineExceeded)

	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-live").Return(
		SessionHistory{
			Record:        baseRec,
			Cursor:        0,
			Positions:     nil,
			Actions:       nil,
			WaitResponses: nil,
		}, true, nil,
	)
	seq3Committed.Store(true)
	historyWake <- struct{}{}
	evLivePatch, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventTranscriptPatches, evLivePatch.Kind)
	require.Equal(t, int64(3), evLivePatch.TranscriptPatches.MustGet().Seq)

	// Assert the append and replacement retain the same grant and omit the secret argument.
	for op, event := range map[string]webcontroller.StreamEvent{"append": evCatchUp, "update": evLivePatch} {
		patch := event.TranscriptPatches.MustGet().Patches[0]
		require.Equal(t, op, patch.Op)
		require.Len(t, patch.Entry.ToolArgs, 1)
		require.Len(t, patch.Entry.ToolArgs[0].FileLinks, 1)
		require.Equal(t, "live", patch.Entry.ToolArgs[0].FileLinks[0].Token)
	}

	// 4. Armed throttle timer fires and emits fleet_changed + session_updated (with uncomparable error!).
	evFleet1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, evFleet1.Kind)
	require.Equal(t, int64(1), evFleet1.FleetRev)

	evFaultSummary, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, evFaultSummary.Kind)
	require.True(t, evFaultSummary.Session.MustGet().Summary.HasWriteFault)
	require.Equal(t, execution.Error, evFaultSummary.Session.MustGet().Summary.Status)

	// 5. Close changes2 with identical state: emits fleet_changed (rev 2) and does NOT emit duplicate session_updated.
	close(changes2)
	evFleet2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, evFleet2.Kind)
	require.Equal(t, int64(2), evFleet2.FleetRev)

	noDupCtx, cancelNoDup := context.WithTimeout(t.Context(), 30*time.Millisecond)
	_, noDupErr := stream.ReadNext(noDupCtx)
	cancelNoDup()
	require.ErrorIs(t, noDupErr, context.DeadlineExceeded)

	// Arrange a policy change without another transcript or fleet wake.
	excluded := faultRec
	excluded.MemoryEligible = false
	source.EXPECT().WorkspaceState().Return(int64(1), nil)

	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-live").Return(SessionHistory{
		Record:        excluded,
		Cursor:        0,
		Positions:     nil,
		Actions:       nil,
		WaitResponses: nil,
	}, true, nil)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{"sf-live": faultView})
	// Act on the workspace signal while the session is idle.
	close(workspaceWake)
	workspaceEvent, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventWorkspaceChanged, workspaceEvent.Kind)
	policyCtx, cancelPolicy := context.WithTimeout(t.Context(), time.Second)
	defer cancelPolicy()
	policyEvent, err := stream.ReadNext(policyCtx)

	// Assert the unchanged transcript still receives a session summary update.
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, policyEvent.Kind)
	require.False(t, policyEvent.Session.MustGet().Summary.MemoryEligible)

	// Assert Close releases history subscription cleanly.
	stream.Close()
	require.True(t, released)
}

// TestOpenStreamWorkspaceChangeForcesSummaryRefresh verifies a workspace wake emits session_updated
// even when the durable SessionSummary is unchanged, while an unchanged throttle tick does not.
func TestOpenStreamWorkspaceChangeForcesSummaryRefresh(t *testing.T) {
	t.Parallel()

	// Arrange an idle watched session whose durable summary remains unchanged across both wakes.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	workspaceWake := make(chan struct{})
	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	historyWake := make(chan struct{}, 1)
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	rec := newTestSessionRecord("sf-idle", "loc-idle", 0, now)
	history := SessionHistory{
		Record:        rec,
		Cursor:        0,
		Positions:     nil,
		Actions:       nil,
		WaitResponses: nil,
	}

	source.EXPECT().WorkspaceState().Return(int64(1), workspaceWake)
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().SubscribeHistory("sf-idle").Return(historyWake, func() {})
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-idle").Return(history, true, nil)
	repo.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-idle",
		After: 0,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}).Return(nil, nil).AnyTimes()
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{}).AnyTimes()

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-idle"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	// Consume the initial session_updated snapshot.
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-idle").Return(history, true, nil)
	initEvent, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, initEvent.Kind)

	// Act by firing an unchanged throttle tick.
	source.EXPECT().SubscribeChanges().Return(changes2)
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-idle").Return(history, true, nil)
	close(changes1)
	fleetEvent, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleetEvent.Kind)

	// Assert ordinary fleet deduplication suppresses a duplicate session_updated.
	noDupCtx, cancelNoDup := context.WithTimeout(t.Context(), 30*time.Millisecond)
	_, noDupErr := stream.ReadNext(noDupCtx)
	cancelNoDup()
	require.ErrorIs(t, noDupErr, context.DeadlineExceeded)

	// Act by firing a workspace wake with the exact same durable SessionSummary.
	source.EXPECT().WorkspaceState().Return(int64(2), nil)
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-idle").Return(history, true, nil)
	close(workspaceWake)
	readCtx, cancelRead := context.WithTimeout(t.Context(), time.Second)
	defer cancelRead()
	wsEvent, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventWorkspaceChanged, wsEvent.Kind)
	require.Equal(t, mo.Some(int64(2)), wsEvent.WorkspaceRev)

	// Assert session_updated is still emitted so controller projection can reflect global config changes.
	sessionEvent, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, sessionEvent.Kind)
	require.True(t, sessionEvent.Session.MustGet().Summary.MemoryEligible)
}

// TestOpenStreamWorkspaceChangeRetriesAfterDeadline verifies a timed-out watched refresh does not
// consume the workspace wake or emit a premature workspace_changed before the retry succeeds.
func TestOpenStreamWorkspaceChangeRetriesAfterDeadline(t *testing.T) {
	t.Parallel()

	// Arrange an idle watched session whose first workspace-triggered summary read hits DeadlineExceeded.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	workspaceWake := make(chan struct{})
	changes := make(chan struct{})
	historyWake := make(chan struct{}, 1)
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	rec := newTestSessionRecord("sf-retry", "loc-retry", 0, now)
	initial := SessionHistory{
		Record:        rec,
		Cursor:        0,
		Positions:     nil,
		Actions:       nil,
		WaitResponses: nil,
	}
	excluded := initial
	excluded.Record.MemoryEligible = false

	source.EXPECT().WorkspaceState().Return(int64(1), workspaceWake)
	source.EXPECT().SubscribeChanges().Return(changes)
	source.EXPECT().SubscribeHistory("sf-retry").Return(historyWake, func() {})
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-retry").Return(initial, true, nil)
	repo.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-retry",
		After: 0,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}).Return(nil, nil).AnyTimes()
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{}).AnyTimes()

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil)
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-retry"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	// Consume the initial session_updated snapshot.
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-retry").Return(initial, true, nil)
	initEvent, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, initEvent.Kind)

	// Act by triggering a workspace wake whose first repository read returns DeadlineExceeded.
	gomock.InOrder(
		source.EXPECT().WorkspaceState().Return(int64(2), make(chan struct{})),
		repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-retry").Return(
			SessionHistory{}, false, context.DeadlineExceeded,
		),
		source.EXPECT().WorkspaceState().Return(int64(2), make(chan struct{})),
		repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-retry").Return(excluded, true, nil),
	)
	close(workspaceWake)
	_, err = stream.ReadNext(t.Context())

	// Assert the first attempt surfaces DeadlineExceeded without queuing workspace_changed.
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Act by retrying ReadNext with a fresh budget.
	readCtx, cancelRead := context.WithTimeout(t.Context(), time.Second)
	defer cancelRead()
	wsEvent, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	sessionEvent, err := stream.ReadNext(readCtx)
	require.NoError(t, err)

	// Assert workspace_changed precedes session_updated with the updated eligibility.
	require.Equal(t, webcontroller.StreamEventWorkspaceChanged, wsEvent.Kind)
	require.Equal(t, mo.Some(int64(2)), wsEvent.WorkspaceRev)
	require.Equal(t, webcontroller.StreamEventSessionUpdated, sessionEvent.Kind)
	require.False(t, sessionEvent.Session.MustGet().Summary.MemoryEligible)
}

// newTestSessionRecord constructs a running managed SessionRecord fixture for stream tests.
func newTestSessionRecord(id, localID string, lastSeq int64, now time.Time) SessionRecord {
	return SessionRecord{
		MemoryEligible:   true,
		TranscriptCursor: 0,
		Waiting:          false,
		View: makeSessionView(
			id, localID, "coder", "", execution.Running, lastSeq, false,
			mo.None[execution.Outcome](), mo.None[string](), mo.None[execution.FailureError](),
		),
		Owner:              "orch-1",
		RootOrchestratorID: "orch-1",
		ParentSessionID:    mo.None[string](),
		Initiator:          "orchestrator",
		Backend:            "local",
		Driver:             "pi_rpc",
		CWD:                "",
		PhysicalCWD:        "/repos/demo",
		ProjectGitDir:      "",
		ProjectDir:         "/repos/demo",
		CreatedAt:          now,
		UpdatedAt:          now,
		LastActivityAt:     now,
		TurnStartedAt:      mo.None[time.Time](),
		LastTurnAt:         mo.None[time.Time](),
		LatestActivityAt:   now,
		Launch:             driver.SavedLaunch{},
	}
}

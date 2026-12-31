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
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// continuityBoot is the fixed daemon identity in stream unit tests.
const continuityBoot = "aabb"

// stubWatchedCheckout keeps the target directory available in stream metadata scenarios.
func stubWatchedCheckout(ctrl *gomock.Controller, snap *MockSessionReadSnapshot) *MockCheckoutInspector {
	snap.EXPECT().ReadCheckoutRegistry(gomock.Any(), gomock.Any()).Return(CheckoutRegistry{}, nil).AnyTimes()
	inspector := NewMockCheckoutInspector(ctrl)
	inspector.EXPECT().InspectCheckouts(gomock.Any(), []string{"/repos/demo"}).
		Return([]workspace.CheckoutInfo{{}}, nil).AnyTimes()
	return inspector
}

// stubStreamCuts supplies default observation subscriptions and continuity cuts.
func stubStreamCuts(source *MockSessionSource) {
	source.EXPECT().SubscribeOutcomes(gomock.Any()).Return(nil, nil).Times(1)
	source.EXPECT().SubscribeTaskActivity(gomock.Any()).Return(nil, nil).MaxTimes(1)
	stubContinuityCuts(source)
}

// stubContinuityCuts supplies a constant live cut for scenarios not mutating continuity revisions.
func stubContinuityCuts(source *MockSessionSource) {
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	}).AnyTimes()
	source.EXPECT().OutcomesCut().Return(OutcomesCut{
		BootID:      continuityBoot,
		OutcomesRev: 0,
	}).AnyTimes()
	source.EXPECT().QuotaState().Return(int64(0), nil).AnyTimes()
}

// requireStreamOpening consumes and verifies the opening confirmation common to non-monitor-only streams.
func requireStreamOpening(t *testing.T, stream webcontroller.TranscriptStream) webcontroller.StreamSync {
	t.Helper()
	ev, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventStreamSynced, ev.Kind)
	sync := ev.Sync.MustGet()
	require.Equal(t, continuityBoot, sync.BootID)
	return sync
}

// TestOpenStreamFleetOnlyEmitsThrottledFleetChanged checks fleet-only streams with no watched session.
func TestOpenStreamFleetOnlyEmitsThrottledFleetChanged(t *testing.T) {
	t.Parallel()
	// Arrange a fleet-only stream without any session attachment.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	stubStreamCuts(source)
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

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	// Act by opening a fleet-only stream and firing changes1.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	requireStreamOpening(t, stream)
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

	// Assert fleet_changed arrives after a fleet notification.
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, ev.Kind)
}

// TestOpenStreamMissingSessionEmitsMissingAndKeepsFleetLive checks SCN.08 behavior on /api/v1/web/stream.
func TestOpenStreamMissingSessionEmitsMissingAndKeepsFleetLive(t *testing.T) {
	t.Parallel()
	// Arrange a stream attached to a nonexistent session while fleet changes still fire.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	stubStreamCuts(source)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().WorkspaceState().Return(int64(0), nil)

	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	released := false
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().SubscribeHistory("sf-gone").Return(make(chan struct{}, 1), func() { released = true })
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-gone").Return(SessionHistory{}, false, nil)
	source.EXPECT().SubscribeChanges().Return(changes2)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	// Act by opening the stream, reading session_missing, then closing changes1 to trigger fleet_changed.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-gone"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	requireStreamOpening(t, stream)
	ev1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	close(changes1)
	ev2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert the missing session releases its history subscription but preserves fleet updates.
	require.True(t, released)
	require.Equal(t, webcontroller.StreamEventSessionMissing, ev1.Kind)
	require.Equal(t, "sf-gone", ev1.MissingSessionID)
	require.Equal(t, webcontroller.StreamEventFleetChanged, ev2.Kind)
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
	stubStreamCuts(source)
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
	svc := New(repo, source, nil, grants, "/injected", mo.None[string](), nil, nil, nil, nil)
	svc.throttleInterval = 40 * time.Millisecond

	// Act: open stream, verify catch-up precedes initial session_updated, test throttle survival across timeout + wake.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-live"),
		AfterSeq:    1,
	})
	require.NoError(t, err)

	// 1. Catch-up transcript_patches (seq 2) MUST precede initial session_updated.
	requireStreamOpening(t, stream)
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
	stubStreamCuts(source)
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

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-idle"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	// Consume the initial session_updated snapshot.
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-idle").Return(history, true, nil)
	requireStreamOpening(t, stream)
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
	stubStreamCuts(source)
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

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil, nil)
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-retry"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()

	// Consume the initial session_updated snapshot.
	repo.EXPECT().ReadSessionHistory(gomock.Any(), "sf-retry").Return(initial, true, nil)
	requireStreamOpening(t, stream)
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

// TestOpenStreamTaskDeduplicatesUnchangedFleetTicks verifies that a task stream suppresses
// task_changed and activity draining on unrelated fleet ticks while reacting to background,
// checkout-origin, and missing-task changes without duplicating task_changed on workspace updates.
func TestOpenStreamTaskDeduplicatesUnchangedFleetTicks(t *testing.T) {
	t.Parallel()
	// Arrange a watched task stream backed by controllable task metadata and checkout origins.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	snap := NewMockSessionReadSnapshot(ctrl)
	source := NewMockSessionSource(ctrl)
	var historyReleased, activityReleased, outcomesReleased bool
	source.EXPECT().SubscribeOutcomes("orch-1").Return(nil, func() { outcomesReleased = true })
	source.EXPECT().SubscribeTaskActivity("orch-1").Return(nil, func() { activityReleased = true })
	stubContinuityCuts(source)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	taskWake := make(chan struct{}, 1)
	source.EXPECT().SubscribeHistory("orch-1").Return((<-chan struct{})(taskWake), func() { historyReleased = true })
	workspaceWake := make(chan struct{})
	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	changes3 := make(chan struct{})
	changes4 := make(chan struct{})
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	chatState := chat.State{
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
		Stopping:     false,
		ID:           "orch-1",
		Epoch:        1,
		Version: execution.Version{
			Revision:  1,
			AttemptID: 2,
		},
		Status:              chat.Working,
		Delivery:            "",
		Outcome:             mo.None[execution.Outcome](),
		Diagnostic:          "",
		Blocked:             false,
		ClosedToCorrections: false,
		Controls:            chat.Controls{},
		Queue:               nil,
		Active:              mo.None[chat.Action](),
		Compaction:          mo.None[string](),
	}
	current := TaskRecord{
		Task: TaskRow{
			WorktreeID:       mo.None[string](),
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			Chat:             mo.Some(chatState),
			ID:               "orch-1",
			Configuration:    mo.Some("antigravity"),
			Title:            mo.Some("Long chat"),
			Registered:       true,
			CWD:              "/repos/demo",
			PhysicalCWD:      "/repos/demo",
			GitCommonDir:     "",
			Initiator:        "",
			Description:      "",
			ActiveCount:      1,
			CreatedAt:        now,
			LatestActivityAt: now,
			Cursor:           10,
			Workflow:         mo.None[RunRow](),
			WorkStage:        mo.None[workstage.Stage](),
		},
		Sessions:  []SessionRecord{newTestSessionRecord("sf-child", "loc-1", 4, now)},
		Workflows: nil,
	}
	found := true
	bg := mo.None[chat.BackgroundProgress]()
	origins := []CheckoutOrigin{
		{
			PhysicalCWD: "/repos/demo",
			WorktreeID:  mo.None[string](),
		},
	}
	source.EXPECT().WorkspaceState().Return(int64(1), workspaceWake)
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{}).AnyTimes()
	source.EXPECT().ChatFaults().Return(map[string]chat.State{}).AnyTimes()
	source.EXPECT().BackgroundProgress("orch-1", int64(1), int64(2)).DoAndReturn(
		func(_ string, _, _ int64) mo.Option[chat.BackgroundProgress] { return bg },
	).AnyTimes()
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, fn func(SessionReadSnapshot) error) error {
			return fn(snap)
		},
	).AnyTimes()
	snap.EXPECT().ReadTask(gomock.Any(), TaskRead{
		ID:     "orch-1",
		Faults: nil,
	}).DoAndReturn(
		func(_ context.Context, _ TaskRead) (TaskRecord, bool, error) {
			return current, found, nil
		},
	).AnyTimes()
	snap.EXPECT().ReadCheckoutOrigins(gomock.Any(), "", "/repos/demo").DoAndReturn(
		func(_ context.Context, _, _ string) ([]CheckoutOrigin, error) {
			return append([]CheckoutOrigin(nil), origins...), nil
		},
	).AnyTimes()
	inspector := stubWatchedCheckout(ctrl, snap)
	// Initial open, background update, and checkout-origin update drain activity; unchanged and missing ticks do not.
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch-1", int64(10), 0, maxLiveCatchUpRows).
		Return(ActivityPage{}, TaskActivityOK, nil)
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch-1", int64(10), historyPageSize, maxLiveCatchUpRows).
		Return(ActivityPage{
			Rows:     nil,
			Attempts: nil,
			More:     false,
		}, TaskActivityOK, nil).Times(3)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), inspector, nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some("orch-1"),
		SessionID:   mo.None[string](),
		AfterSeq:    10,
	})
	require.NoError(t, err)
	defer stream.Close()

	// A task without a digest opens unconfirmed and gets one task invalidation.
	sync := requireStreamOpening(t, stream)
	require.Equal(t, mo.Some(false), sync.TaskSynced)
	ev1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventTaskChanged, ev1.Kind)

	// Act by firing an unrelated fleet change while orch-1 metadata and cursor stay unchanged.
	source.EXPECT().SubscribeChanges().Return(changes2)
	close(changes1)
	fleet1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet1.Kind)

	// Assert no spurious task_changed follows the unchanged fleet tick.
	noTaskCtx, cancelNoTask := context.WithTimeout(t.Context(), 35*time.Millisecond)
	_, noTaskErr := stream.ReadNext(noTaskCtx)
	cancelNoTask()
	require.ErrorIs(t, noTaskErr, context.DeadlineExceeded)

	// Act by changing live background progress and firing the next fleet change.
	bg = mo.Some(chat.BackgroundProgress{
		Waiting:   false,
		Subagents: 1,
		Commands:  0,
	})
	source.EXPECT().SubscribeChanges().Return(changes3)
	close(changes2)
	fleet2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	taskEv, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert background progress changes emit both fleet_changed and task_changed.
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet2.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, taskEv.Kind)

	// Act by adding a peer task origin in the same project and firing a fleet change.
	origins = append(origins, CheckoutOrigin{
		PhysicalCWD: "/repos/demo/sub",
		WorktreeID:  mo.None[string](),
	})
	source.EXPECT().SubscribeChanges().Return(changes4)
	close(changes3)
	fleet3, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	originTaskEv, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert project checkout-origin changes emit task_changed so chat_count stays accurate.
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet3.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, originTaskEv.Kind)

	// Act by removing the task from durable storage and firing another fleet tick.
	found = false
	source.EXPECT().SubscribeChanges().Return(make(chan struct{}))
	close(changes4)
	fleet4, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	noMissingCtx, cancelNoMissing := context.WithTimeout(t.Context(), 35*time.Millisecond)
	_, noMissingErr := stream.ReadNext(noMissingCtx)
	cancelNoMissing()

	// Assert a missing task emits only fleet_changed and does not queue task_changed.
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet4.Kind)
	require.ErrorIs(t, noMissingErr, context.DeadlineExceeded)

	// Act by triggering an unrelated workspace change without a direct task wake.
	source.EXPECT().WorkspaceState().Return(int64(2), nil)
	close(workspaceWake)
	wsEv, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	noWsTaskCtx, cancelNoWsTask := context.WithTimeout(t.Context(), 35*time.Millisecond)
	_, noWsTaskErr := stream.ReadNext(noWsTaskCtx)
	cancelNoWsTask()

	// Assert workspace_changed is not paired with a duplicate task_changed.
	require.Equal(t, webcontroller.StreamEventWorkspaceChanged, wsEv.Kind)
	require.ErrorIs(t, noWsTaskErr, context.DeadlineExceeded)

	// Assert Close releases all subscriptions specific to this stream.
	stream.Close()
	require.True(t, historyReleased)
	require.True(t, activityReleased)
	require.True(t, outcomesReleased)
}

// TestOpenStreamTaskRetriesKeepaliveAndDirectWake verifies that a keepalive deadline during digest
// sampling retries on the next ReadNext without another broadcast, and a direct task wake forces
// task_changed even when durable SQLite fields compare equal.
func TestOpenStreamTaskRetriesKeepaliveAndDirectWake(t *testing.T) {
	t.Parallel()
	// Arrange a watched task stream whose first post-bootstrap digest hits a keepalive deadline.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	snap := NewMockSessionReadSnapshot(ctrl)
	source := NewMockSessionSource(ctrl)
	stubStreamCuts(source)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	taskWake := make(chan struct{}, 1)
	source.EXPECT().SubscribeHistory("orch-1").Return((<-chan struct{})(taskWake), func() {})
	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	current := TaskRecord{
		Task: TaskRow{
			WorktreeID:       mo.None[string](),
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			Chat:             mo.None[chat.State](),
			ID:               "orch-1",
			Configuration:    mo.None[string](),
			Title:            mo.Some("Quiet chat"),
			Registered:       true,
			CWD:              "/repos/demo",
			PhysicalCWD:      "/repos/demo",
			GitCommonDir:     "",
			Initiator:        "",
			Description:      "",
			ActiveCount:      0,
			CreatedAt:        now,
			LatestActivityAt: now,
			Cursor:           10,
			Workflow:         mo.None[RunRow](),
			WorkStage:        mo.None[workstage.Stage](),
		},
		Sessions:  nil,
		Workflows: nil,
	}
	failNext := false
	source.EXPECT().WorkspaceState().Return(int64(1), nil)
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{}).AnyTimes()
	source.EXPECT().ChatFaults().Return(map[string]chat.State{}).AnyTimes()
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, fn func(SessionReadSnapshot) error) error {
			if failNext {
				failNext = false
				return context.DeadlineExceeded
			}
			return fn(snap)
		},
	).AnyTimes()
	snap.EXPECT().ReadTask(gomock.Any(), TaskRead{
		ID:     "orch-1",
		Faults: nil,
	}).DoAndReturn(
		func(_ context.Context, _ TaskRead) (TaskRecord, bool, error) {
			return current, true, nil
		},
	).AnyTimes()
	snap.EXPECT().ReadCheckoutOrigins(gomock.Any(), "", "/repos/demo").Return(nil, nil).AnyTimes()
	inspector := stubWatchedCheckout(ctrl, snap)
	// Drain runs on open, on the retried metadata change, and on the forced direct wake.
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch-1", int64(10), 0, maxLiveCatchUpRows).
		Return(ActivityPage{}, TaskActivityOK, nil)
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch-1", int64(10), historyPageSize, maxLiveCatchUpRows).
		Return(ActivityPage{
			Rows:     nil,
			Attempts: nil,
			More:     false,
		}, TaskActivityOK, nil).Times(3)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), inspector, nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some("orch-1"),
		SessionID:   mo.None[string](),
		AfterSeq:    10,
	})
	require.NoError(t, err)
	defer stream.Close()

	// Consume the opening confirmation and initial invalidation.
	requireStreamOpening(t, stream)
	initial, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventTaskChanged, initial.Kind)

	// Act by changing task metadata while simulating a keepalive deadline during digest sampling.
	current.Task.Title = mo.Some("Renamed chat")
	failNext = true
	source.EXPECT().SubscribeChanges().Return(changes2)
	close(changes1)
	_, deadlineErr := stream.ReadNext(t.Context())

	// Assert the first ReadNext returns DeadlineExceeded, and the next reads recover both events without another wake.
	require.ErrorIs(t, deadlineErr, context.DeadlineExceeded)
	fleet1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	task1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet1.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, task1.Kind)

	// Act by sending a targeted task wake (e.g. Git branch deletion or stop fence) without changing SQLite fields.
	taskWake <- struct{}{}
	source.EXPECT().SubscribeChanges().Return(make(chan struct{}))
	close(changes2)
	fleet2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	task2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert the direct wake still emits task_changed despite an unchanged SQLite digest and arms activity drain.
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet2.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, task2.Kind)
	drainCtx, cancelDrain := context.WithTimeout(t.Context(), 35*time.Millisecond)
	_, drainErr := stream.ReadNext(drainCtx)
	cancelDrain()
	require.ErrorIs(t, drainErr, context.DeadlineExceeded)
}

// TestWatchedTaskStartupStatus verifies startup_status triggers selected-task invalidation and updates GetTask
// only while starting.
func TestWatchedTaskStartupStatus(t *testing.T) {
	t.Parallel()

	// Arrange a starting managed chat on epoch 4 watched by an OpenStream session.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	snap := NewMockSessionReadSnapshot(ctrl)
	now := time.Date(2026, time.December, 30, 15, 0, 0, 0, time.UTC)
	var chatState chat.State
	chatState.ID = "orch-start"
	chatState.Status = chat.Starting
	chatState.Epoch = 4
	current := TaskRecord{
		Task: TaskRow{
			WorktreeID:       mo.None[string](),
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			Chat:             mo.Some(chatState),
			ID:               "orch-start",
			Configuration:    mo.Some("coding"),
			Title:            mo.Some("Starting chat"),
			Registered:       true,
			CWD:              "/repos/demo",
			PhysicalCWD:      "/repos/demo",
			GitCommonDir:     "",
			Initiator:        "",
			Description:      "",
			ActiveCount:      0,
			CreatedAt:        now,
			LatestActivityAt: now,
			Cursor:           0,
			Workflow:         mo.None[RunRow](),
			WorkStage:        mo.None[workstage.Stage](),
		},
		Sessions:  nil,
		Workflows: nil,
	}
	status := mo.None[string]()
	changes1 := make(chan struct{})
	changes2 := make(chan struct{})
	changes3 := make(chan struct{})
	stubStreamCuts(source)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().SubscribeHistory("orch-start").Return((<-chan struct{})(make(chan struct{}, 1)), func() {})
	source.EXPECT().WorkspaceState().Return(int64(1), nil)
	source.EXPECT().SubscribeChanges().Return(changes1)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{}).AnyTimes()
	source.EXPECT().ChatFaults().Return(map[string]chat.State{}).AnyTimes()
	source.EXPECT().StartupStatus("orch-start", int64(4)).DoAndReturn(
		func(_ string, _ int64) mo.Option[string] { return status },
	).AnyTimes()
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, fn func(SessionReadSnapshot) error) error {
			return fn(snap)
		},
	).AnyTimes()
	snap.EXPECT().ReadTask(gomock.Any(), TaskRead{
		ID:     "orch-start",
		Faults: nil,
	}).DoAndReturn(
		func(_ context.Context, _ TaskRead) (TaskRecord, bool, error) {
			return current, true, nil
		},
	).AnyTimes()
	snap.EXPECT().ReadTaskCursors(gomock.Any(), "orch-start").Return(nil, nil).AnyTimes()
	snap.EXPECT().ReadTaskItemSpans(gomock.Any(), "orch-start").Return(nil, nil).AnyTimes()
	snap.EXPECT().ReadTaskBatch(gomock.Any(), gomock.Any()).Return(ActivityPage{}, nil).AnyTimes()
	snap.EXPECT().ReadCheckoutOrigins(gomock.Any(), "", "/repos/demo").Return([]CheckoutOrigin{{
		PhysicalCWD: "/repos/demo",
		WorktreeID:  mo.None[string](),
	}}, nil).AnyTimes()
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch-start", int64(0), gomock.Any(), maxLiveCatchUpRows).
		Return(ActivityPage{}, TaskActivityOK, nil).AnyTimes()
	inspector := stubWatchedCheckout(ctrl, snap)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), inspector, nil, nil, nil)
	svc.throttleInterval = 15 * time.Millisecond

	readTask := func() webcontroller.TaskSnapshot {
		t.Helper()
		task, err := svc.GetTask(t.Context(), webcontroller.TaskQuery{
			ID: "orch-start",
			Page: webcontroller.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.None[int64](),
				Seek:         mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Limit:        10,
			},
		})
		require.NoError(t, err)
		return task
	}

	// Act by reading the initial task snapshot and opening a selected-task stream anchored to its digest.
	before := readTask()
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.Some(before.MetadataDigest),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some("orch-start"),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer stream.Close()
	requireStreamOpening(t, stream)

	// Act by publishing only startup_status with the same revision and cursor, then waking the stream.
	const retrying = "Retrying startup (2/4 in 2s) · model catalog unavailable: TLS handshake timeout"
	status = mo.Some(retrying)
	source.EXPECT().SubscribeChanges().Return(changes2)
	close(changes1)
	readCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	fleet1, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	task1, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	during := readTask()

	// Assert the selected-task stream emitted task_changed for the status-only change and GetTask reflects it.
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet1.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, task1.Kind)
	require.True(t, before.StartupStatus.IsNone())
	require.Equal(t, mo.Some(retrying), during.StartupStatus)
	require.NotEqual(t, before.MetadataDigest, during.MetadataDigest)

	// Act by clearing startup_status while still Starting and waking the stream again.
	status = mo.None[string]()
	source.EXPECT().SubscribeChanges().Return(changes3)
	close(changes2)
	fleet2, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	task2, err := stream.ReadNext(readCtx)
	require.NoError(t, err)
	cleared := readTask()

	// Assert clearing startup_status while Starting also invalidates the selected task and restores the digest.
	require.Equal(t, webcontroller.StreamEventFleetChanged, fleet2.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, task2.Kind)
	require.True(t, cleared.StartupStatus.IsNone())
	require.Equal(t, before.MetadataDigest, cleared.MetadataDigest)

	// Act by moving the chat to Ready while a stale startup_status remains in the mock source.
	status = mo.Some(retrying)
	readyState := chatState
	readyState.Status = chat.Ready
	current.Task.Chat = mo.Some(readyState)
	afterReady := readTask()

	// Assert GetTask suppresses startup_status once the chat leaves Starting.
	require.True(t, afterReady.StartupStatus.IsNone())
}

// TestDelegatedContextUsageChangesDigestAndSessionSummary verifies live context updates invalidate both projections.
func TestDelegatedContextUsageChangesDigestAndSessionSummary(t *testing.T) {
	t.Parallel()
	// Arrange a task record with one delegated session and identical transcript cursors across usage transitions.
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	cut := FleetCut{
		BootID:      "boot-1",
		RegistryRev: 1,
		FleetRev:    0,
	}
	task := TaskRecord{
		Task: TaskRow{
			WorktreeID:       mo.None[string](),
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			Chat:             mo.None[chat.State](),
			ID:               "orch-1",
			Configuration:    mo.None[string](),
			Title:            mo.None[string](),
			Registered:       true,
			CWD:              "/repos/demo",
			PhysicalCWD:      "/repos/demo",
			GitCommonDir:     "",
			Initiator:        "",
			Description:      "",
			ActiveCount:      1,
			CreatedAt:        now,
			LatestActivityAt: now,
			Cursor:           5,
			Workflow:         mo.None[RunRow](),
			WorkStage:        mo.None[workstage.Stage](),
		},
		Sessions:  nil,
		Workflows: nil,
	}
	record := newTestSessionRecord("sf-child", "loc-1", 4, now)
	project := func(
		usage mo.Option[execution.ContextUsage],
	) (webcontroller.SessionSummary, [32]byte, normalizedSessionSummary) {
		t.Helper()
		rec := record
		rec.View.ContextUsage = usage
		summary := buildSessionSummary(&rec, nil)
		digest, err := computeTaskMetadataDigest(
			cut,
			task,
			mo.None[chat.BackgroundProgress](),
			mo.None[string](),
			nil,
			[]webcontroller.SessionSummary{summary},
			false,
		)
		require.NoError(t, err)
		detail := webcontroller.SessionDetail{
			Summary:       summary,
			Backend:       rec.Backend,
			Driver:        rec.Driver,
			Model:         mo.None[string](),
			Thinking:      mo.None[string](),
			LastEventSeq:  rec.View.LastSeq,
			HasRuntime:    rec.View.HasRuntime,
			Response:      mo.None[string](),
			TurnStartedAt: rec.TurnStartedAt,
		}
		return summary, digest, normalizeSessionSummary(&detail)
	}

	// Act across absent -> known -> zero -> cleared usage transitions without changing any cursor or turn field.
	knownUsage := mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(42000)),
		LimitTokens: 100000,
	})
	zeroUsage := mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 100000,
	})
	sNone, dNone, nNone := project(mo.None[execution.ContextUsage]())
	sKnown, dKnown, nKnown := project(knownUsage)
	sZero, dZero, nZero := project(zeroUsage)
	sCleared, dCleared, nCleared := project(mo.None[execution.ContextUsage]())

	// Assert summary carries the snapshot and both task digest and normalized detail detect every transition.
	require.True(t, sNone.ContextUsage.IsNone())
	require.Equal(t, knownUsage, sKnown.ContextUsage)
	require.Equal(t, zeroUsage, sZero.ContextUsage)
	require.True(t, sCleared.ContextUsage.IsNone())
	require.NotEqual(t, dNone, dKnown)
	require.NotEqual(t, dKnown, dZero)
	require.NotEqual(t, dZero, dCleared)
	require.Equal(t, dNone, dCleared)
	require.NotEqual(t, nNone, nKnown)
	require.NotEqual(t, nKnown, nZero)
	require.NotEqual(t, nZero, nCleared)
	require.Equal(t, nNone, nCleared)
}

// TestSessionUsageChangesDigestSummaryAndChatFaultOverlay checks digest invalidation and fault overlays.
func TestSessionUsageChangesDigestSummaryAndChatFaultOverlay(t *testing.T) {
	t.Parallel()
	// Arrange a task record with a managed chat and one delegated session.
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	cut := FleetCut{
		BootID:      "boot-1",
		RegistryRev: 1,
		FleetRev:    0,
	}
	var baseChat chat.State
	baseChat.ID = "orch-1"
	baseChat.Status = chat.Ready
	baseChat.Version = execution.Version{
		Revision:  3,
		AttemptID: 1,
	}
	task := TaskRecord{
		Task: TaskRow{
			WorktreeID:       mo.None[string](),
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			Chat:             mo.Some(baseChat),
			ID:               "orch-1",
			Configuration:    mo.None[string](),
			Title:            mo.None[string](),
			Registered:       true,
			CWD:              "/repos/demo",
			PhysicalCWD:      "/repos/demo",
			GitCommonDir:     "",
			Initiator:        "",
			Description:      "",
			ActiveCount:      1,
			CreatedAt:        now,
			LatestActivityAt: now,
			Cursor:           5,
			Workflow:         mo.None[RunRow](),
			WorkStage:        mo.None[workstage.Stage](),
		},
		Sessions:  nil,
		Workflows: nil,
	}
	record := newTestSessionRecord("sf-child", "loc-1", 4, now)
	project := func(
		chatUsage, sessionUsage mo.Option[execution.SessionUsage],
	) ([32]byte, normalizedSessionSummary) {
		t.Helper()
		tr := task
		st := baseChat
		st.SessionUsage = chatUsage
		tr.Task.Chat = mo.Some(st)
		rec := record
		rec.View.SessionUsage = sessionUsage
		summary := buildSessionSummary(&rec, nil)
		digest, err := computeTaskMetadataDigest(
			cut,
			tr,
			mo.None[chat.BackgroundProgress](),
			mo.None[string](),
			nil,
			[]webcontroller.SessionSummary{summary},
			false,
		)
		require.NoError(t, err)
		detail := webcontroller.SessionDetail{
			Summary:       summary,
			Backend:       rec.Backend,
			Driver:        rec.Driver,
			Model:         mo.None[string](),
			Thinking:      mo.None[string](),
			LastEventSeq:  rec.View.LastSeq,
			HasRuntime:    rec.View.HasRuntime,
			Response:      mo.None[string](),
			TurnStartedAt: rec.TurnStartedAt,
		}
		return digest, normalizeSessionSummary(&detail)
	}

	// Act across absent, managed usage, and delegated usage changes.
	u1 := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1200)),
		InputTokens:       mo.Some(int64(900)),
		OutputTokens:      mo.Some(int64(300)),
		CachedInputTokens: mo.Some(int64(400)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.05,
			Currency: "USD",
		}),
	})
	u2 := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(2400)),
		InputTokens:       mo.Some(int64(1800)),
		OutputTokens:      mo.Some(int64(600)),
		CachedInputTokens: mo.Some(int64(800)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.10,
			Currency: "USD",
		}),
	})
	dNone, nNone := project(mo.None[execution.SessionUsage](), mo.None[execution.SessionUsage]())
	dChat, nChat := project(u1, mo.None[execution.SessionUsage]())
	dSess1, nSess1 := project(u1, u1)
	dSess2, nSess2 := project(u1, u2)

	// Assert task digest changes for chat and delegated usage, and summary detects delegated usage changes.
	require.NotEqual(t, dNone, dChat)
	require.Equal(t, nNone, nChat)
	require.NotEqual(t, dChat, dSess1)
	require.NotEqual(t, dSess1, dSess2)
	require.NotEqual(t, nNone, nSess1)
	require.NotEqual(t, nSess1, nSess2)

	// Act by applying a chat fault without SessionUsage over a persisted row carrying SessionUsage.
	row := task.Task
	persisted := baseChat
	persisted.SessionUsage = u1
	row.Chat = mo.Some(persisted)
	fault := baseChat
	fault.Status = chat.Failed
	fault.Blocked = true
	fault.Diagnostic = "storage failed"
	applyChatFault(&row, map[string]chat.State{"orch-1": fault})

	// Assert the fault overlay preserves the persisted cumulative SessionUsage.
	require.Equal(t, chat.Failed, row.Chat.MustGet().Status)
	require.Equal(t, u1, row.Chat.MustGet().SessionUsage)
}

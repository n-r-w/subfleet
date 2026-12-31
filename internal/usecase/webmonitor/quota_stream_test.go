//go:build !integration

package webmonitor

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
)

// TestOpenStreamQuotaAttachDetachAndIdleDelivery verifies non-monitor-only streams attach quota tracking,
// emit quota_changed while idle in waitForWake, skip unchanged revisions, and detach on Close.
func TestOpenStreamQuotaAttachDetachAndIdleDelivery(t *testing.T) {
	t.Parallel()
	// Arrange a fleet-only stream with tracked quota client lifecycle and sequential quota wake channels.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	tracker := NewMockQuotaClientTracker(ctrl)

	var detachCalls int
	tracker.EXPECT().AttachClient().Return(func() { detachCalls++ }).Times(1)

	wake0 := make(chan struct{})
	wake1 := make(chan struct{})
	wake2 := make(chan struct{})
	gomock.InOrder(
		source.EXPECT().QuotaState().Return(int64(1), wake0),
		source.EXPECT().QuotaState().Return(int64(1), wake1),
		source.EXPECT().QuotaState().Return(int64(2), wake2),
	)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().WorkspaceState().Return(int64(0), nil)
	source.EXPECT().SubscribeChanges().Return(nil)
	source.EXPECT().SubscribeOutcomes("").Return(nil, nil)
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	})
	source.EXPECT().OutcomesCut().Return(OutcomesCut{
		BootID:      continuityBoot,
		OutcomesRev: 0,
	})

	svc := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, tracker, nil)

	// Act by opening the stream, consuming opening sync, waking with a stale revision, then advancing.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		TaskID:      mo.None[string](),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		Monitor:     false,
		MonitorOnly: false,
	})
	require.NoError(t, err)
	requireStreamOpening(t, stream)

	readCh := make(chan webcontroller.StreamEvent, 1)
	errCh := make(chan error, 1)
	go func() {
		ev, readErr := stream.ReadNext(t.Context())
		if readErr != nil {
			errCh <- readErr
			return
		}
		readCh <- ev
	}()

	close(wake0)
	close(wake1)

	var ev webcontroller.StreamEvent
	select {
	case readErr := <-errCh:
		require.NoError(t, readErr)
	case ev = <-readCh:
	}

	// Assert quota_changed carries the advanced revision and Close detaches exactly once.
	require.Equal(t, webcontroller.StreamEventQuotaChanged, ev.Kind)
	require.Equal(t, mo.Some(int64(2)), ev.QuotaRev)
	require.Zero(t, detachCalls)
	stream.Close()
	stream.Close()
	require.Equal(t, 1, detachCalls)
}

// TestOpenStreamQuotaDetachesOnEarlyErrors verifies quota attachment releases cleanly when OpenStream fails early.
func TestOpenStreamQuotaDetachesOnEarlyErrors(t *testing.T) {
	t.Parallel()

	t.Run("opening sync failure", func(t *testing.T) {
		t.Parallel()
		// Arrange a task stream whose opening sync read fails after attaching quota tracking.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionQueryRepository(ctrl)
		source := NewMockSessionSource(ctrl)
		tracker := NewMockQuotaClientTracker(ctrl)

		var detached int
		tracker.EXPECT().AttachClient().Return(func() { detached++ }).Times(1)
		source.EXPECT().QuotaState().Return(int64(0), nil)
		source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
		source.EXPECT().WorkspaceState().Return(int64(0), nil)
		source.EXPECT().SubscribeChanges().Return(nil)
		source.EXPECT().SubscribeOutcomes("task-1").Return(nil, nil)
		source.EXPECT().SubscribeHistory("task-1").Return(nil, nil)
		source.EXPECT().SubscribeTaskActivity("task-1").Return(nil, nil)
		source.EXPECT().FleetCut().Return(FleetCut{
			BootID:      continuityBoot,
			FleetRev:    0,
			RegistryRev: 0,
		})
		source.EXPECT().OutcomesCut().Return(OutcomesCut{
			BootID:      continuityBoot,
			OutcomesRev: 0,
		})
		syncErr := errors.New("task activity read failed")
		repo.EXPECT().ReadTaskActivity(gomock.Any(), "task-1", int64(0), 0, maxLiveCatchUpRows).
			Return(ActivityPage{}, TaskActivityMissing, syncErr)

		svc := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, tracker, nil)

		// Act by opening the task stream.
		stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
			TaskID:      mo.Some("task-1"),
			SessionID:   mo.None[string](),
			AfterSeq:    0,
			TaskDigest:  mo.None[string](),
			FleetCut:    mo.None[string](),
			OutcomesCut: mo.None[string](),
			Monitor:     false,
			MonitorOnly: false,
		})

		// Assert OpenStream returns the error and detaches the quota client before returning.
		require.Nil(t, stream)
		require.ErrorIs(t, err, syncErr)
		require.Equal(t, 1, detached)
	})

	t.Run("session history failure", func(t *testing.T) {
		t.Parallel()
		// Arrange a session stream whose history lookup fails after attaching quota tracking.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionQueryRepository(ctrl)
		source := NewMockSessionSource(ctrl)
		tracker := NewMockQuotaClientTracker(ctrl)

		var detached int
		tracker.EXPECT().AttachClient().Return(func() { detached++ }).Times(1)
		source.EXPECT().QuotaState().Return(int64(0), nil)
		source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
		source.EXPECT().WorkspaceState().Return(int64(0), nil)
		source.EXPECT().SubscribeChanges().Return(nil)
		source.EXPECT().SubscribeOutcomes("").Return(nil, nil)
		source.EXPECT().SubscribeHistory("sess-1").Return(nil, nil)
		source.EXPECT().FleetCut().Return(FleetCut{
			BootID:      continuityBoot,
			FleetRev:    0,
			RegistryRev: 0,
		})
		source.EXPECT().OutcomesCut().Return(OutcomesCut{
			BootID:      continuityBoot,
			OutcomesRev: 0,
		})
		historyErr := errors.New("history unavailable")
		repo.EXPECT().ReadSessionHistory(gomock.Any(), "sess-1").Return(SessionHistory{}, false, historyErr)

		svc := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, tracker, nil)

		// Act by opening the session stream.
		stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
			TaskID:      mo.None[string](),
			SessionID:   mo.Some("sess-1"),
			AfterSeq:    0,
			TaskDigest:  mo.None[string](),
			FleetCut:    mo.None[string](),
			OutcomesCut: mo.None[string](),
			Monitor:     false,
			MonitorOnly: false,
		})

		// Assert OpenStream returns the error and detaches the quota client before returning.
		require.Nil(t, stream)
		require.ErrorIs(t, err, historyErr)
		require.Equal(t, 1, detached)
	})
}

// TestOpenStreamMonitorOnlySkipsQuotaAttach verifies monitor-only streams never attach quota polling.
func TestOpenStreamMonitorOnlySkipsQuotaAttach(t *testing.T) {
	t.Parallel()
	// Arrange a monitor-only stream with strict mocks expecting zero quota calls.
	ctrl := gomock.NewController(t)
	source := NewMockSessionSource(ctrl)
	factory := NewMockMonitorFeedFactory(ctrl)
	feed := NewMockMonitorFeed(ctrl)
	tracker := NewMockQuotaClientTracker(ctrl)

	factory.EXPECT().OpenFeed(gomock.Any()).Return(feed, nil).Times(1)
	feed.EXPECT().Close().Times(1)

	svc := New(nil, source, nil, nil, "", mo.None[string](), nil, nil, factory, tracker, nil)

	// Act by opening and closing a monitor-only stream.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		TaskID:      mo.None[string](),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		Monitor:     true,
		MonitorOnly: true,
	})

	// Assert the stream opens cleanly without attaching quota tracking or reading QuotaState.
	require.NoError(t, err)
	stream.Close()
}

// TestOpenStreamQuotaDeliveredInBusyInterleavedLane verifies sustained monitor traffic and successive
// quota wakes alternate fairly without either lane starving the other.
func TestOpenStreamQuotaDeliveredInBusyInterleavedLane(t *testing.T) {
	t.Parallel()
	// Arrange a stream with a continuously ready monitor feed and successive quota revision wakes.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	factory := NewMockMonitorFeedFactory(ctrl)
	feed := NewMockMonitorFeed(ctrl)
	tracker := NewMockQuotaClientTracker(ctrl)

	wake0 := make(chan struct{})
	wake1 := make(chan struct{})
	wake2 := make(chan struct{})
	wake3 := make(chan struct{})
	factory.EXPECT().OpenFeed(gomock.Any()).Return(feed, nil).Times(1)
	feed.EXPECT().Close().Times(1)
	tracker.EXPECT().AttachClient().Return(func() {}).Times(1)
	gomock.InOrder(
		source.EXPECT().QuotaState().Return(int64(4), wake0),
		source.EXPECT().QuotaState().Return(int64(5), wake1),
		source.EXPECT().QuotaState().Return(int64(6), wake2),
		source.EXPECT().QuotaState().Return(int64(7), wake3),
	)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().RegistryState().Return(int64(0), nil)
	source.EXPECT().SubscribeChanges().Return(nil)
	source.EXPECT().SubscribeOutcomes("").Return(nil, nil)
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	})
	source.EXPECT().OutcomesCut().Return(OutcomesCut{
		BootID:      continuityBoot,
		OutcomesRev: 0,
	})

	monitorEvent := taskSignal(webcontroller.StreamEventMonitorUpdate)
	feed.EXPECT().TryNext().Return(monitorEvent, true).AnyTimes()

	svc := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, factory, tracker, nil)

	// Act by opening the stream, reading stream_synced, and closing successive quota wakes while the feed stays busy.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		TaskID:      mo.None[string](),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		Monitor:     true,
		MonitorOnly: false,
	})
	require.NoError(t, err)
	defer stream.Close()
	requireStreamOpening(t, stream)

	close(wake0)
	first, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	close(wake1)
	second, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	third, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	close(wake2)
	fourth, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	fifth, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	sixth, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert quota_changed and monitor_update alternate cleanly without either lane starving the other.
	require.Equal(t, webcontroller.StreamEventQuotaChanged, first.Kind)
	require.Equal(t, mo.Some(int64(5)), first.QuotaRev)
	require.Equal(t, webcontroller.StreamEventMonitorUpdate, second.Kind)
	require.Equal(t, webcontroller.StreamEventQuotaChanged, third.Kind)
	require.Equal(t, mo.Some(int64(6)), third.QuotaRev)
	require.Equal(t, webcontroller.StreamEventMonitorUpdate, fourth.Kind)
	require.Equal(t, webcontroller.StreamEventQuotaChanged, fifth.Kind)
	require.Equal(t, mo.Some(int64(7)), fifth.QuotaRev)
	require.Equal(t, webcontroller.StreamEventMonitorUpdate, sixth.Kind)
}

// TestOpenStreamQuotaSamplesAfterAttachAndPreservesOpeningSync verifies quota sampling follows AttachClient
// and queued opening-sync frames drain before any ready quota_changed wake is interleaved.
func TestOpenStreamQuotaSamplesAfterAttachAndPreservesOpeningSync(t *testing.T) {
	t.Parallel()
	// Arrange an opening task stream where AttachClient runs before QuotaState and quotaWake is already closed.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	tracker := NewMockQuotaClientTracker(ctrl)

	wake0 := make(chan struct{})
	wake1 := make(chan struct{})
	close(wake0)
	gomock.InOrder(
		tracker.EXPECT().AttachClient().Return(func() {}).Times(1),
		source.EXPECT().QuotaState().Return(int64(1), wake0),
		source.EXPECT().QuotaState().Return(int64(2), wake1),
	)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().WorkspaceState().Return(int64(0), nil)
	source.EXPECT().SubscribeChanges().Return(nil)
	source.EXPECT().SubscribeOutcomes("task-1").Return(nil, nil)
	source.EXPECT().SubscribeHistory("task-1").Return(nil, nil)
	source.EXPECT().SubscribeTaskActivity("task-1").Return(nil, nil)
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	})
	source.EXPECT().OutcomesCut().Return(OutcomesCut{
		BootID:      continuityBoot,
		OutcomesRev: 0,
	})
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "task-1", int64(0), 0, maxLiveCatchUpRows).
		Return(ActivityPage{}, TaskActivityMissing, nil)

	svc := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, tracker, nil)

	// Act by opening a stream whose opening sync queues both stream_synced and task_changed.
	stream, err := svc.OpenStream(t.Context(), webcontroller.StreamRequest{
		TaskID:      mo.Some("task-1"),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
		TaskDigest:  mo.Some("digest-old"),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		Monitor:     false,
		MonitorOnly: false,
	})
	require.NoError(t, err)
	defer stream.Close()

	first, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	second, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	third, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert opening sync finishes (stream_synced then task_changed) before quota_changed is delivered.
	require.Equal(t, webcontroller.StreamEventStreamSynced, first.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, second.Kind)
	require.Equal(t, webcontroller.StreamEventQuotaChanged, third.Kind)
	require.Equal(t, mo.Some(int64(2)), third.QuotaRev)
}

// TestOpenStreamQuotaAlternatesWithTaskReplay verifies task catch-up emits its first replayed activity
// before interleaving quota_changed while still delivering quota_changed without starvation during replay.
func TestOpenStreamQuotaAlternatesWithTaskReplay(t *testing.T) {
	t.Parallel()
	// Arrange a task stream positioned right after opening sync with two durable activity rows and a ready quota wake.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)

	wake0 := make(chan struct{})
	wake1 := make(chan struct{})
	close(wake0)
	source.EXPECT().QuotaState().Return(int64(2), wake1).Times(1)

	rows := []ActivityRow{
		fileActivity(1, "first"),
		fileActivity(2, "second"),
	}
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "task-1", int64(0), historyPageSize, maxLiveCatchUpRows).
		Return(ActivityPage{
			Rows:     rows,
			Attempts: nil,
			More:     false,
		}, TaskActivityOK, nil).Times(1)

	var stream transcriptStream
	stream.service = New(
		repo,
		source,
		nil,
		NewMockFileGrantIssuer(ctrl),
		"",
		mo.None[string](),
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	stream.task = "task-1"
	stream.drainTask = true
	stream.quotaRev = 1
	stream.quotaWake = wake0
	stream.quotaLast = true
	stream.pending = []webcontroller.StreamEvent{
		taskSignal(webcontroller.StreamEventStreamSynced),
		taskSignal(webcontroller.StreamEventTaskChanged),
	}

	// Act by reading opening sync, first page of replayed activity, and then interleaved quota_changed.
	ev0, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	ev1, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	ev2, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	ev3, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	ev4, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert opening sync and page 1 drain completely before quota_changed is interleaved.
	require.Equal(t, webcontroller.StreamEventStreamSynced, ev0.Kind)
	require.Equal(t, webcontroller.StreamEventTaskChanged, ev1.Kind)
	require.Equal(t, webcontroller.StreamEventTaskActivity, ev2.Kind)
	require.Equal(t, int64(1), ev2.Activity.MustGet().Cursor)
	require.Equal(t, webcontroller.StreamEventTaskActivity, ev3.Kind)
	require.Equal(t, int64(2), ev3.Activity.MustGet().Cursor)
	require.Equal(t, webcontroller.StreamEventQuotaChanged, ev4.Kind)
	require.Equal(t, mo.Some(int64(2)), ev4.QuotaRev)
}

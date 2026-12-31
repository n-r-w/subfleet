//go:build !integration

package webmonitor

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestRejectedTaskStreamDoesNotDrainAgain checks that activity and forced metadata wakes cannot reuse a stale cursor.
func TestRejectedTaskStreamDoesNotDrainAgain(t *testing.T) {
	t.Parallel()
	// Arrange a subscribed task whose opening backlog is already too large.
	ctrl := gomock.NewController(t)
	repo, source := NewMockSessionQueryRepository(ctrl), NewMockSessionSource(ctrl)
	service := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, nil, nil)
	stubContinuityCuts(source)
	activity, forced, deletion := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	source.EXPECT().WorkspaceState().Return(int64(0), nil)
	source.EXPECT().SubscribeChanges().Return(nil)
	source.EXPECT().SubscribeDeletedTasks().Return(deletion, func() []string { return []string{"orch"} }, nil)
	source.EXPECT().SubscribeOutcomes("orch").Return(nil, nil)
	source.EXPECT().SubscribeTaskActivity("orch").Return(activity, nil)
	source.EXPECT().SubscribeHistory("orch").Return(forced, nil)
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch", int64(0), 0, maxLiveCatchUpRows).
		Return(ActivityPage{}, TaskActivityGap, nil)

	// Act by opening and reading the ordered bootstrap frames.
	stream, err := service.OpenStream(t.Context(), web.StreamRequest{
		TaskID:      mo.Some("orch"),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		Monitor:     false,
		MonitorOnly: false,
	})
	require.NoError(t, err)
	t.Cleanup(stream.Close)
	synced, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	reset, err := stream.ReadNext(t.Context())
	require.NoError(t, err)

	// Assert the rejected opening never confirms cached metadata and resets immediately.
	require.Equal(t, web.StreamEventStreamSynced, synced.Kind)
	require.Equal(t, mo.Some(false), synced.Sync.MustGet().TaskSynced)
	require.Equal(t, web.StreamEventTaskReset, reset.Kind)

	// Act on both targeted wake paths, followed by a deletion.
	taskStream, ok := stream.(*transcriptStream)
	require.True(t, ok)
	activity <- struct{}{}
	forced <- struct{}{}
	require.NoError(t, taskStream.queueWatchedTask(t.Context()))
	require.NoError(t, taskStream.drainActivity(t.Context()))
	deletion <- struct{}{}
	event, err := stream.ReadNext(t.Context())

	// Assert deletion is still delivered without another repository drain or task invalidation.
	require.NoError(t, err)
	require.Equal(t, web.StreamEventTasksDeleted, event.Kind)
	require.Equal(t, []string{"orch"}, event.DeletedTaskIDs)
}

// TestOpenStreamReleasesOutputSubscriptionsOnFailure checks cleanup before initialization completes.
func TestOpenStreamReleasesOutputSubscriptionsOnFailure(t *testing.T) {
	t.Parallel()
	// Arrange a task stream whose opening metadata read fails after subscribing.
	ctrl := gomock.NewController(t)
	repo, source := NewMockSessionQueryRepository(ctrl), NewMockSessionSource(ctrl)
	service := New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, nil, nil)
	stubContinuityCuts(source)
	source.EXPECT().WorkspaceState().Return(int64(0), nil)
	source.EXPECT().SubscribeChanges().Return(nil)
	source.EXPECT().SubscribeDeletedTasks().Return(nil, nil, nil)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{})
	var releases []string
	source.EXPECT().SubscribeOutcomes("orch").Return(nil, func() { releases = append(releases, "outcomes") })
	source.EXPECT().SubscribeTaskActivity("orch").Return(nil, func() { releases = append(releases, "activity") })
	source.EXPECT().SubscribeHistory("orch").Return(nil, func() { releases = append(releases, "history") })
	failure := errors.New("snapshot unavailable")
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch", int64(0), 0, maxLiveCatchUpRows).
		Return(ActivityPage{}, TaskActivityOK, nil)
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).Return(failure)

	// Act by attempting to open the task stream.
	stream, err := service.OpenStream(t.Context(), web.StreamRequest{
		TaskID:      mo.Some("orch"),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		Monitor:     false,
		MonitorOnly: false,
	})

	// Assert the original error is returned and no subscriber remains registered.
	require.ErrorIs(t, err, failure)
	require.Nil(t, stream)
	require.ElementsMatch(t, []string{"activity", "outcomes", "history"}, releases)
}

// TestTaskActivityWakeDeliversAttentionWithoutMetadata checks the output lane's live projection.
func TestTaskActivityWakeDeliversAttentionWithoutMetadata(t *testing.T) {
	t.Parallel()
	// Arrange an idle watched stream and a live page with eligible and ineligible facts.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	wake := make(chan struct{}, 1)
	var stream transcriptStream
	stream.service = New(
		repo,
		NewMockSessionSource(ctrl),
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
	stream.task, stream.activityWake = "orch", wake
	kinds := []execution.OutputKind{execution.Text, execution.Text, execution.Text, execution.Thinking}
	rows := make([]ActivityRow, len(kinds), len(kinds)+1)
	for i, kind := range kinds {
		rows[i] = fileActivity(int64(i+1), "a response")
		rows[i].Kind = execution.EventKind(kind)
		rows[i].ActiveManagedRoot = i != 2
	}
	blank := rows[1].Chat.MustGet()
	blank.Text = "\u2003"
	rows[1].Chat = mo.Some(blank)
	var change ActivityRow
	change.Cursor, change.Kind, change.ActiveManagedRoot = 5, execution.OutgoingChange, true
	change.OutgoingChange = mo.Some(OutgoingChangeFact{
		Origin:        string(web.OrdinaryOutgoing),
		AttemptID:     1,
		OperationID:   "",
		TargetCursor:  0,
		QueueRevision: 7,
		Returned:      true,
		Status:        "",
		Diagnostic:    "",
	})
	rows = append(rows, change)
	repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch", int64(0), historyPageSize, maxLiveCatchUpRows).
		Return(ActivityPage{
			Rows:     rows,
			Attempts: nil,
			More:     false,
		}, TaskActivityOK, nil)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	// Act by waking only the activity lane.
	wake <- struct{}{}

	// Assert ordered activity without a digest read, and only qualifying text marked for attention.
	for i, want := range []bool{true, false, false, false, false} {
		event, err := stream.ReadNext(ctx)
		require.NoError(t, err)
		require.Equal(t, web.StreamEventTaskActivity, event.Kind)
		item := event.Activity.MustGet()
		require.Equal(t, int64(i+1), item.Cursor)
		require.Equal(t, want, item.AttentionEligible)
		if item.Cursor == change.Cursor {
			require.True(t, item.OutgoingChange.MustGet().Returned)
		}
	}
	require.Equal(t, change.Cursor, stream.cursor)
}

// TestFleetWakeRemainsPromptDuringReadyActivity checks that the new output lane cannot delay metadata indefinitely.
func TestFleetWakeRemainsPromptDuringReadyActivity(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a watched stream with ready activity and a concurrent fleet-visible commit.
		ctrl := gomock.NewController(t)
		repo, source := NewMockSessionQueryRepository(ctrl), NewMockSessionSource(ctrl)
		stubContinuityCuts(source)
		source.EXPECT().InspectLiveFaults().Return(nil)
		source.EXPECT().SubscribeChanges().Return(nil)
		repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).Return(nil)
		var stream transcriptStream
		defer stream.Close()
		stream.service = New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, nil, nil)
		stream.task, stream.throttleInterval = "orch", time.Millisecond
		fleet := make(chan struct{})
		close(fleet)
		stream.changes = fleet
		stream.pending = []web.StreamEvent{
			taskSignal(web.StreamEventTaskActivity),
			taskSignal(web.StreamEventTaskActivity),
		}

		// Act by consuming one row, letting the metadata deadline pass and consuming the queued row.
		for range 2 {
			event, err := stream.ReadNext(t.Context())
			require.NoError(t, err)
			require.Equal(t, web.StreamEventTaskActivity, event.Kind)
			time.Sleep(time.Millisecond)
		}

		// Assert the fleet event is already ready, without waiting for a fresh throttle window.
		ctx, cancel := context.WithTimeout(t.Context(), time.Microsecond)
		defer cancel()
		event, err := stream.ReadNext(ctx)
		require.NoError(t, err)
		require.Equal(t, web.StreamEventFleetChanged, event.Kind)
	})
}

// TestIndependentWakesDuringReadyActivity checks registry and deletion delivery between output pages.
func TestIndependentWakesDuringReadyActivity(t *testing.T) {
	t.Parallel()
	// Arrange consecutive nonempty reads, each leaving another activity wake buffered.
	ctrl := gomock.NewController(t)
	repo, source := NewMockSessionQueryRepository(ctrl), NewMockSessionSource(ctrl)
	activity := make(chan struct{}, 1)
	workspace, deleted := make(chan struct{}), make(chan struct{}, 1)
	var stream transcriptStream
	stream.service = New(repo, source, nil, nil, "", mo.None[string](), nil, nil, nil, nil, nil)
	stream.task, stream.activityWake = "orch", activity
	stream.workspaceWake, stream.deletionWake = workspace, deleted
	stream.takeDeleted = func() []string { return []string{"other"} }
	for cursor := range int64(4) {
		repo.EXPECT().ReadTaskActivity(gomock.Any(), "orch", cursor, historyPageSize, maxLiveCatchUpRows).
			DoAndReturn(func(context.Context, string, int64, int, int) (ActivityPage, TaskActivityStatus, error) {
				activity <- struct{}{}
				return ActivityPage{
					Rows:     []ActivityRow{fileActivity(cursor+1, "reply")},
					Attempts: nil,
					More:     false,
				}, TaskActivityOK, nil
			}).MaxTimes(1)
	}
	source.EXPECT().WorkspaceState().Return(int64(1), nil).MaxTimes(1)
	activity <- struct{}{}
	event, err := stream.ReadNext(t.Context())
	require.NoError(t, err)
	require.Equal(t, web.StreamEventTaskActivity, event.Kind)

	// Act by publishing both independent signals before the next ready page is drained.
	close(workspace)
	deleted <- struct{}{}
	events := make([]web.StreamEvent, 3)
	for i := range events {
		events[i], err = stream.ReadNext(t.Context())
		require.NoError(t, err)
	}

	// Assert the workspace revision and deleted IDs are delivered before another activity read.
	require.Equal(t, web.StreamEventWorkspaceChanged, events[0].Kind)
	require.Equal(t, int64(1), events[0].WorkspaceRev.MustGet())
	require.Equal(t, web.StreamEventTasksDeleted, events[1].Kind)
	require.Equal(t, []string{"other"}, events[1].DeletedTaskIDs)
	require.Equal(t, web.StreamEventTaskActivity, events[2].Kind)
	require.Equal(t, int64(2), events[2].Activity.MustGet().Cursor)
}

// TestOutcomesWakeSurvivesKeepaliveAndReadyActivity checks coalescing without starving attention.
func TestOutcomesWakeSurvivesKeepaliveAndReadyActivity(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a stream with one background attention wake.
		var stream transcriptStream
		defer stream.Close()
		outcomes, activity := make(chan struct{}, 1), make(chan struct{}, 1)
		stream.outcomesWake, stream.activityWake = outcomes, activity
		outcomes <- struct{}{}

		// Act by allowing a keepalive deadline to expire before the attention batch is due.
		deadline, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		_, err := stream.ReadNext(deadline)
		cancel()
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Empty(t, outcomes)
		outcomes <- struct{}{}
		activity <- struct{}{}
		stream.pending = []web.StreamEvent{
			taskSignal(web.StreamEventTaskActivity),
			taskSignal(web.StreamEventTaskActivity),
		}
		time.Sleep(outcomesThrottleInterval)

		// Assert attention is delivered without draining the ready activity queue first.
		frame, err := stream.ReadNext(t.Context())
		require.NoError(t, err)
		require.Equal(t, web.StreamEventOutcomesChanged, frame.Kind)
		for range 2 {
			frame, err = stream.ReadNext(t.Context())
			require.NoError(t, err)
			require.Equal(t, web.StreamEventTaskActivity, frame.Kind)
		}
		require.Empty(t, outcomes)
	})
}

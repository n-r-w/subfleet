//go:build !integration

package webmonitor

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// TestTaskWindowGrantsOnlyEmittedItems restricts file grant issuance to selected arguments and messages.
func TestTaskWindowGrantsOnlyEmittedItems(t *testing.T) {
	t.Parallel()
	// Arrange a posted prompt in its original directory and a file-bearing lookahead outside the page.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	read := NewMockSessionReadSnapshot(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	}).AnyTimes()
	grants := NewMockFileGrantIssuer(ctrl)
	record := TaskRecord{
		Backend: mo.None[config.Backend](),
		Task: TaskRow{
			WorktreeID:       mo.None[string](),
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			Chat:             mo.None[chat.State](),
			ID:               "task",
			Configuration:    mo.None[string](),
			Title:            mo.None[string](),
			Registered:       false,
			CWD:              "",
			PhysicalCWD:      "",
			GitCommonDir:     "",
			Initiator:        "",
			Description:      "",
			ActiveCount:      0,
			CreatedAt:        time.Time{},
			LatestActivityAt: time.Time{},
			Cursor:           0,
			Workflow:         mo.None[RunRow](),
			WorkStage:        mo.None[workstage.Stage](),
		},
		Sessions:  nil,
		Workflows: nil,
	}
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, call func(SessionReadSnapshot) error) error { return call(read) },
	)
	read.EXPECT().ReadTask(gomock.Any(), gomock.Any()).Return(record, true, nil)
	read.EXPECT().ReadTaskCursors(gomock.Any(), "task").Return([]int64{1, 2}, nil)
	read.EXPECT().ReadTaskItemSpans(gomock.Any(), "task").Return(nil, nil)
	read.EXPECT().ReadCheckoutRegistry(gomock.Any(), gomock.Any()).Return(CheckoutRegistry{}, nil)
	posted := fileActivity(1, "inspect ./selected.md")
	posted.Kind, posted.ManagedCWD = execution.OrdinaryPosted, "/original"
	read.EXPECT().ReadTaskBatch(gomock.Any(), gomock.Any()).Return(ActivityPage{
		Rows:     []ActivityRow{posted, fileActivity(2, "[probe](probe.md)")},
		Attempts: nil,
		More:     false,
	}, nil)
	source.EXPECT().InspectLiveFaults().Return(nil)
	source.EXPECT().ChatFaults().Return(nil)
	grants.EXPECT().IssueGrant(web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   "task",
	}, "/original/selected.md").Return("grant")
	monitor := New(repo, source, nil, grants, "", mo.None[string](), nil, nil, nil, nil, nil)

	// Act by requesting only the first visible item.
	snapshot, err := monitor.GetTask(t.Context(), web.TaskQuery{
		ID: "task",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.Some(int64(0)),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	})

	// Assert the lookahead affects the flag without minting a grant or exposing its body.
	require.NoError(t, err)
	require.True(t, snapshot.HasAfter)
	require.Len(t, snapshot.Timeline, 1)
	require.Equal(t, web.OrdinaryOutgoing, snapshot.Timeline[0].Outgoing.MustGet().Origin)
	require.Len(t, snapshot.Timeline[0].FileLinks, 1)
	require.Equal(t, "grant", snapshot.Timeline[0].FileLinks[0].Token)
}

// TestTaskWindowExcludesInternalLifecycleRows verifies internal lifecycle records never count or trip edge flags.
func TestTaskWindowExcludesInternalLifecycleRows(t *testing.T) {
	t.Parallel()
	// Arrange leading bindings, one visible answer, and a trailing internal-only suffix.
	allRows := []ActivityRow{
		lifecycleActivity(1, execution.LaunchBound),
		lifecycleActivity(2, execution.BackendBound),
		fileActivity(3, "visible answer"),
		lifecycleActivity(4, execution.CheckpointSaved),
		lifecycleActivity(5, execution.InterruptIntent),
		lifecycleActivity(6, execution.ObservationLost),
		lifecycleActivity(7, execution.RuntimeBound),
		lifecycleActivity(8, execution.RuntimeReleased),
		lifecycleActivity(9, execution.SessionSuspended),
	}
	cases := []struct {
		name       string
		page       web.TimelinePage
		wantCursor []int64
		wantBefore bool
		wantAfter  bool
	}{
		{
			name: "head forward skips leading bindings and ignores trailing internal suffix",
			page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.Some(int64(0)),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
			},
			wantCursor: []int64{3},
			wantBefore: false,
			wantAfter:  false,
		},
		{
			name: "default tail skips trailing internal suffix and ignores leading bindings",
			page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
			},
			wantCursor: []int64{3},
			wantBefore: false,
			wantAfter:  false,
		},
		{
			name: "forward after visible item returns empty for internal-only suffix",
			page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.Some(int64(3)),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
			},
			wantCursor: nil,
			wantBefore: true,
			wantAfter:  false,
		},
		{
			name: "backward before visible item returns empty for internal-only prefix",
			page: web.TimelinePage{
				Before:       mo.Some(int64(3)),
				After:        mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
			},
			wantCursor: nil,
			wantBefore: false,
			wantAfter:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			read := NewMockSessionReadSnapshot(ctrl)
			read.EXPECT().ReadTaskCursors(gomock.Any(), "task").Return([]int64{1, 2, 3, 4, 5, 6, 7, 8, 9}, nil)
			read.EXPECT().ReadTaskItemSpans(gomock.Any(), "task").Return(nil, nil)
			read.EXPECT().ReadTaskBatch(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
				func(_ context.Context, batch TaskBatch) (ActivityPage, error) {
					var matched []ActivityRow
					for _, row := range allRows {
						if (batch.Direction == Forward && row.Cursor > batch.Boundary) ||
							(batch.Direction == Backward && row.Cursor < batch.Boundary) {
							matched = append(matched, row)
						}
					}
					return ActivityPage{
						Rows:     matched,
						Attempts: nil,
						More:     false,
					}, nil
				},
			)

			// Act by selecting the requested window against the task snapshot.
			window, err := readTaskWindow(t.Context(), read, web.TaskQuery{
				ID:   "task",
				Page: tc.page,
			})

			// Assert only visible items are returned and edge flags ignore internal lifecycle rows.
			require.NoError(t, err)
			require.Equal(t, tc.wantBefore, window.hasBefore)
			require.Equal(t, tc.wantAfter, window.hasAfter)
			var gotCursors []int64
			for _, row := range window.rows {
				gotCursors = append(gotCursors, row.activity.Cursor)
			}
			require.Equal(t, tc.wantCursor, gotCursors)
		})
	}
}

// TestTaskWindowKeepsOnlyTheUnavoidableOversizedComponent checks a shared sparse rank budget.
func TestTaskWindowKeepsOnlyTheUnavoidableOversizedComponent(t *testing.T) {
	t.Parallel()
	// Arrange two overlapping mandatory items, with an optional tool extending past them.
	positions := make(historyPositions, 300)
	for i := range positions {
		positions[i] = int64(100 * (i + 1))
	}
	spans := []TaskItemSpan{
		{First: positions[0], Last: positions[21], IsTool: true},
		{First: positions[1], Last: positions[100], IsTool: false},
		{First: positions[21], Last: positions[290], IsTool: true},
		{First: positions[100], Last: positions[260], IsTool: false},
	}
	cut := newTaskCut(positions, spans)

	// Act by selecting the required component as the seed.
	require.True(t, cut.include(positions[42], spans, 0, positions[299]))

	// Assert the mandatory closure is indivisible, but adjacent rows and optional widening are rejected.
	expected := CursorSpan{
		First: positions[1],
		Last:  positions[260],
	}
	require.Equal(t, expected, cut.selected)
	require.False(t, cut.include(positions[261], spans, 0, positions[299]))
	require.Equal(t, expected, cut.selected)

	// Act by selecting outside the oversized component first.
	cut.selected = CursorSpan{}
	require.True(t, cut.include(positions[0], spans, 0, positions[299]))
	require.False(t, cut.include(positions[1], spans, 0, positions[299]))

	// Assert a non-seed component cannot expand the existing page over budget.
	require.Equal(t, CursorSpan{
		First: positions[0],
		Last:  positions[0],
	}, cut.selected)
}

// lifecycleActivity represents one internal lifecycle row on the task timeline.
func lifecycleActivity(cursor int64, kind execution.EventKind) ActivityRow {
	return taskWindowActivity(cursor, kind, "", mo.None[chat.Item]())
}

// fileActivity represents one complete standalone answer in the task projection test.
func fileActivity(cursor int64, text string) ActivityRow {
	fact := chat.Item{
		NestedTools:         nil,
		ToolBackground:      false,
		InterruptedAnswerID: mo.None[string](),
		ToolID:              "",
		ToolSubject:         "",
		ToolServer:          "",
		ToolOutput:          "",
		ToolArgs:            nil,
		ToolFailed:          false,
		Images:              nil,
		MessageID:           0,
		AttemptID:           0,
		ID:                  "",
		Text:                text,
		CallID:              "",
		Tool:                "",
		TargetID:            "",
		Diagnostic:          "",
		Delivery:            "",
		Delta:               false,
	}
	return taskWindowActivity(cursor, execution.EventKind(execution.Text), "/app", mo.Some(fact))
}

// taskWindowActivity constructs one timeline row without related journal or session facts.
func taskWindowActivity(cursor int64, kind execution.EventKind, cwd string, item mo.Option[chat.Item]) ActivityRow {
	return ActivityRow{
		Outgoing:          OutgoingFact{},
		OutgoingChange:    mo.None[OutgoingChangeFact](),
		ActiveManagedRoot: false,
		ChildSettlement:   mo.None[ChildSettlement](),
		ManagedCWD:        cwd,
		AttemptID:         0,
		Action:            mo.None[delegation.Action](),
		Seq:               mo.None[int64](),
		Chat:              item,
		Cursor:            cursor,
		CreatedAt:         time.Time{},
		CompletedAt:       mo.None[time.Time](),
		ToolFirstCursor:   0,
		ToolLastCursor:    0,
		ToolCompletedAt:   mo.None[time.Time](),
		ToolResultFailed:  false,
		Kind:              kind,
		SessionID:         mo.None[string](),
		PromptNumber:      mo.None[int64](),
		Outcome:           mo.None[execution.Outcome](),
		StoppedBy:         mo.None[string](),
		Workflow:          mo.None[workflow.Event](),
	}
}

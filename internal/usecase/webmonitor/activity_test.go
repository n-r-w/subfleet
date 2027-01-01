//go:build !integration

package webmonitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestFleetActivityProjection verifies pure activity counting, exclusions, and compact metadata projection.
func TestFleetActivityProjection(t *testing.T) {
	t.Parallel()
	// Arrange aligned rows and cards across working, compacting, native, child-only, external, idle, and archived tasks.
	noOutcome := mo.None[execution.Outcome]()

	runningRow := navigationRow("chat-running", "/wt/feat", chat.Working, 50, 90, noOutcome)
	runningRow.Title = mo.Some("Ship topbar")
	runningRow.ActiveCount = 2
	runningCard := taskCard(&runningRow)
	runningCard.Worktree = mo.Some(web.TaskWorktree{
		ID:             mo.Some("wt-feat"),
		Path:           "/wt/feat",
		Branch:         mo.Some("feat/topbar"),
		IsLinked:       true,
		Ownership:      mo.Some(workspace.OwnershipManaged),
		ChatCount:      1,
		Removed:        false,
		BranchExists:   true,
		BranchOccupied: false,
	})
	runningCard.Workflow = mo.Some(web.TaskWorkflow{
		RunID:        "run-1",
		WorkflowID:   "coding",
		StageID:      "implement",
		Status:       workflow.Active,
		CWD:          "/wt/feat",
		PhysicalCWD:  "/wt/feat",
		Revision:     1,
		SessionID:    mo.None[string](),
		Description:  mo.None[string](),
		StageSummary: mo.None[string](),
		Reason:       mo.None[string](),
	})

	compactingRow := navigationRow("chat-compacting", "/wt/removed", chat.Ready, 40, 80, noOutcome)
	compactingState := compactingRow.Chat.MustGet()
	compactingState.Compaction = mo.Some("op-compact")
	compactingRow.Chat = mo.Some(compactingState)
	compactingCard := taskCard(&compactingRow)
	compactingCard.Worktree = mo.Some(web.TaskWorktree{
		ID:             mo.Some("wt-removed"),
		Path:           "/wt/removed",
		Branch:         mo.None[string](),
		IsLinked:       true,
		Ownership:      mo.Some(workspace.OwnershipManaged),
		ChatCount:      1,
		Removed:        true,
		BranchExists:   false,
		BranchOccupied: false,
	})
	compactingCard.Workflow = mo.Some(web.TaskWorkflow{
		RunID:        "run-2",
		WorkflowID:   "coding",
		StageID:      "accept",
		Status:       workflow.Failed,
		CWD:          "/wt/removed",
		PhysicalCWD:  "/wt/removed",
		Revision:     2,
		SessionID:    mo.None[string](),
		Description:  mo.None[string](),
		StageSummary: mo.None[string](),
		Reason:       mo.None[string](),
	})

	nativeRow := navigationRow("chat-native", "/alpha", chat.Ready, 35, 75, noOutcome)
	nativeState := nativeRow.Chat.MustGet()
	nativeState.Active = mo.Some(chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "op-native",
		Kind:               chat.Native,
		Text:               "",
		AttemptID:          0,
		CapabilityRevision: 0,
	})
	nativeRow.Chat = mo.Some(nativeState)
	nativeCard := taskCard(&nativeRow)
	nativeCard.Worktree = mo.Some(web.TaskWorktree{
		ID:             mo.None[string](),
		Path:           "/alpha",
		Branch:         mo.Some("main"),
		IsLinked:       false,
		Ownership:      mo.None[workspace.Ownership](),
		ChatCount:      1,
		Removed:        false,
		BranchExists:   true,
		BranchOccupied: false,
	})

	childOnlyRow := navigationRow("chat-child-only", "/alpha", chat.Ready, 30, 70, noOutcome)
	childOnlyRow.Title = mo.Some("Reviewing diff")
	childOnlyRow.ActiveCount = 1
	childOnlyCard := taskCard(&childOnlyRow)

	externalRow := navigationRow("ext-active", "/beta", "external", 20, 60, noOutcome)
	externalRow.Description = "External review"
	externalRow.ActiveCount = 1
	externalCard := taskCard(&externalRow)

	idleRow := navigationRow("chat-idle", "/beta", chat.Ready, 10, 50, noOutcome)
	idleCard := taskCard(&idleRow)

	archivedRow := navigationRow("chat-archived", "/beta", chat.Working, 5, 45, noOutcome)
	archivedRow.ArchivedAt = mo.Some(time.UnixMilli(100))
	archivedRow.ActiveCount = 3
	archivedCard := taskCard(&archivedRow)

	rows := []TaskRow{runningRow, compactingRow, nativeRow, childOnlyRow, externalRow, idleRow, archivedRow}
	cards := []web.Task{runningCard, compactingCard, nativeCard, childOnlyCard, externalCard, idleCard, archivedCard}

	// Act by projecting daemon-wide activity from the aligned inputs.
	got := fleetActivity(rows, cards)

	// Assert running chats and subagents count independently, archived/idle are excluded, and metadata matches.
	require.Equal(t, 3, got.RunningChats)
	require.Equal(t, 4, got.ActiveSubagents)
	require.Len(t, got.Items, 5)

	require.Equal(t, "chat-running", got.Items[0].ID)
	require.True(t, got.Items[0].RunningChat)
	require.Equal(t, 2, got.Items[0].ActiveSubagents)
	require.Equal(t, mo.Some(web.ActiveAgentWorktree{
		Branch:  mo.Some("feat/topbar"),
		Removed: false,
	}), got.Items[0].Worktree)
	require.Equal(t, mo.Some(web.ActiveAgentWorkflow{
		WorkflowID: "coding",
		StageID:    "implement",
	}), got.Items[0].Workflow)

	require.Equal(t, "chat-compacting", got.Items[1].ID)
	require.True(t, got.Items[1].RunningChat)
	require.Equal(t, mo.Some(web.ActiveAgentWorktree{
		Branch:  mo.None[string](),
		Removed: true,
	}), got.Items[1].Worktree)
	require.True(t, got.Items[1].Workflow.IsNone())

	require.Equal(t, "chat-native", got.Items[2].ID)
	require.True(t, got.Items[2].RunningChat)
	require.True(t, got.Items[2].Worktree.IsNone())

	require.Equal(t, "chat-child-only", got.Items[3].ID)
	require.False(t, got.Items[3].RunningChat)
	require.Equal(t, 1, got.Items[3].ActiveSubagents)

	require.Equal(t, "ext-active", got.Items[4].ID)
	require.Equal(t, web.TaskExternal, got.Items[4].Kind)
	require.False(t, got.Items[4].RunningChat)
	require.Equal(t, 1, got.Items[4].ActiveSubagents)
}

// TestListTasksFleetActivity verifies ListTasks applies faults, keeps creation order, and ignores list filters.
func TestListTasksFleetActivity(t *testing.T) {
	t.Parallel()
	// Arrange older and newer active tasks plus a working task overlaid with a live chat fault.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	probes := NewMockCheckoutInspector(ctrl)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)

	noOutcome := mo.None[execution.Outcome]()
	older := navigationRow("chat-older", "/alpha", chat.Working, 10, 90, noOutcome)
	newer := navigationRow("chat-newer", "/beta", chat.Working, 20, 50, noOutcome)
	faulted := navigationRow("chat-faulted", "/beta", chat.Working, 30, 80, noOutcome)
	faultedState := faulted.Chat.MustGet()
	fault := chat.Fault{
		ID:         faulted.ID,
		Version:    faultedState.Version,
		Diagnostic: "storage",
	}
	rows := []TaskRow{older, faulted, newer}

	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    1,
		RegistryRev: 1,
	}).AnyTimes()
	source.EXPECT().InspectLiveFaults().Return(nil).AnyTimes()
	source.EXPECT().ChatFaults().Return(map[string]chat.Fault{"chat-faulted": fault}).AnyTimes()
	source.EXPECT().BackgroundProgress(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(mo.None[chat.BackgroundProgress]()).AnyTimes()
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ []FaultOverride) (TaskNavigation, error) {
			return TaskNavigation{
				Tasks:            slices.Clone(rows),
				Registry:         CheckoutRegistry{},
				GroupMemberships: nil,
			}, nil
		},
	).Times(2)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(2)

	// Act through both a zero-match filtered active query and an archived paginated query.
	filteredPage, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.Some("no-match"),
		SearchMode:  web.TaskSearchAll,
		Limit:       1,
		Offset:      0,
	})
	require.NoError(t, err)

	archivedPage, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    true,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.None[string](),
		SearchMode:  web.TaskSearchAll,
		Limit:       1,
		Offset:      0,
	})
	require.NoError(t, err)

	// Assert both views exclude the faulted chat, order newest creation first, and match identically.
	require.Empty(t, filteredPage.Tasks)
	require.Equal(t, 2, filteredPage.Activity.RunningChats)
	require.Equal(t, []string{"chat-newer", "chat-older"}, []string{
		filteredPage.Activity.Items[0].ID,
		filteredPage.Activity.Items[1].ID,
	})
	require.Equal(t, filteredPage.Activity, archivedPage.Activity)
}

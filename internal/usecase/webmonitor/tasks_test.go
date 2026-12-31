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
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// TestTaskOrdering orders navigation by creation and returns split membership only on the opening page.
func TestTaskOrdering(t *testing.T) {
	t.Parallel()
	// Arrange an older working chat with newer activity, ties, an unknown project, and empty registrations.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	}).AnyTimes()
	probes := NewMockCheckoutInspector(ctrl)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.Some("daemon-user"), probes, nil, nil, nil)
	outcomes := map[string]mo.Option[execution.Outcome]{
		"e": mo.Some(execution.Stopped),
		"g": mo.Some(execution.Failed),
		"h": mo.Some(execution.Completed),
	}
	rows := []TaskRow{
		navigationRow("a", "/alpha", chat.Working, 1, 9, outcomes["a"]),
		navigationRow("b", "/alpha", chat.Working, 2, 8, outcomes["b"]),
		navigationRow("c", "/alpha", chat.Working, 2, 8, outcomes["c"]),
		navigationRow("d", "", "external", 3, 7, outcomes["d"]),
		navigationRow("e", "/Zeta", chat.Ready, 4, 6, outcomes["e"]),
		navigationRow("f", "/Zeta", "created", 5, 5, outcomes["f"]),
		navigationRow("g", "/Zeta", chat.Failed, 4, 4, outcomes["g"]),
		navigationRow("h", "/Zeta", chat.Ready, 3, 3, outcomes["h"]),
	}
	empty := []workspace.Project{
		{
			MemoryExcluded: false,
			Key:            "empty-b",
			Name:           "bravo",
			RootPath:       "/bravo",
			GitCommonDir:   mo.None[string](),
			Explicit:       true,
			DisplayName:    mo.None[string](),
			SetupScript:    mo.None[string](),
			CreatedAtMs:    0,
			UpdatedAtMs:    0,
		},
		{
			MemoryExcluded: false,
			Key:            "empty-a",
			Name:           "able",
			DisplayName:    mo.Some("Able"),
			RootPath:       "/able",
			GitCommonDir:   mo.None[string](),
			Explicit:       true,
			SetupScript:    mo.None[string](),
			CreatedAtMs:    0,
			UpdatedAtMs:    0,
		},
	}
	nameOrder := []string{"Able", "alpha", "bravo", "Zeta", "Unknown project"}
	for _, tc := range []struct {
		projectSort   web.ProjectSort
		ids, groups   []string
		limit, offset int
		remaining     map[string][]string
	}{
		{
			projectSort: web.ProjectSortLatestChat,
			ids:         []string{"f", "g", "e", "h", "d", "c", "b", "a"},
			groups:      []string{"Zeta", "Unknown project", "alpha", "Able", "bravo"},
			limit:       len(rows),
			offset:      0,
			remaining:   nil,
		},
		{
			projectSort: web.ProjectSortName,
			ids:         []string{"c", "b", "a", "f", "g", "e", "h", "d"},
			groups:      nameOrder,
			limit:       len(rows),
			offset:      0,
			remaining:   nil,
		},
		{
			projectSort: web.ProjectSortName,
			ids:         []string{"c", "b"},
			groups:      nameOrder,
			limit:       2,
			offset:      0,
			remaining:   map[string][]string{"alpha": {"a"}},
		},
		{
			projectSort: web.ProjectSortName,
			ids:         []string{"a", "f"},
			groups:      nameOrder,
			limit:       2,
			offset:      2,
			remaining:   map[string][]string{"Zeta": {"g", "e", "h"}},
		},
		{
			projectSort: web.ProjectSortName,
			ids:         []string{"g", "e"},
			groups:      nameOrder,
			limit:       2,
			offset:      4,
			remaining:   nil,
		},
		{
			projectSort: web.ProjectSortName,
			ids:         []string{"c", "b", "a"},
			groups:      nameOrder,
			limit:       3,
			offset:      0,
			remaining:   nil,
		},
	} {
		repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{
			Tasks: slices.Clone(rows),
			Registry: CheckoutRegistry{
				Projects:  empty,
				Worktrees: nil,
			},
		}, nil)
		probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations)
		source.EXPECT().InspectLiveFaults().Return(nil)
		source.EXPECT().ChatFaults().Return(nil)
		// Act on full pages, a split group's opening or continuation, and an exact group boundary.
		page, err := svc.ListTasks(t.Context(), web.TasksQuery{
			Archived:       false,
			ProjectSort:    tc.projectSort,
			TaskSort:       web.TaskSortCreated,
			ParkedLast:     false,
			StageFilter:    web.StageFilter{},
			Checkout:       mo.None[string](),
			Project:        mo.None[string](),
			Search:         mo.None[string](),
			HideExternal:   false,
			ActiveWorkflow: false,
			Limit:          tc.limit,
			Offset:         tc.offset,
		})
		// Assert page order, unchanged recorded outcomes, and exactly the opening group's ordered tail.
		require.NoError(t, err)
		require.Equal(t, mo.Some("daemon-user"), page.HostUser)
		var ids, groups []string
		for _, card := range page.Tasks {
			ids = append(ids, card.ID)
			require.Equal(t, outcomes[card.ID], card.Outcome, card.ID)
			for _, row := range rows {
				if row.ID == card.ID {
					require.Equal(t, row.CreatedAt, card.CreatedAt)
					break
				}
			}
		}
		names := make(map[string]string)
		var projectNames []string
		for _, project := range page.Projects {
			names[project.Key] = project.Name
			projectNames = append(projectNames, project.Name)
		}
		for _, group := range page.Groups {
			name := names[group.Key]
			groups = append(groups, name)
			require.Equal(t, tc.remaining[name], group.RemainingTaskIDs, "group %s at offset %d", name, tc.offset)
			if group.Key == "empty-a" || group.Key == "empty-b" {
				require.Zero(t, group.Count)
			}
		}
		require.Equal(t, tc.groups, projectNames)
		require.Equal(t, tc.groups, groups, tc.projectSort)
		require.Equal(t, tc.ids, ids, tc.projectSort)
	}
}

// TestTaskStageOrdering filters and sorts within projects before pagination without perturbing project order.
func TestTaskStageOrdering(t *testing.T) {
	t.Parallel()
	// Arrange a newer parked Alpha task, mixed stages, an empty registry project and an archived pair.
	ctrl := gomock.NewController(t)
	repo, source, probes := NewMockSessionQueryRepository(
		ctrl,
	), NewMockSessionSource(
		ctrl,
	), NewMockCheckoutInspector(
		ctrl,
	)
	source.EXPECT().FleetCut().Return(FleetCut{
		BootID:      continuityBoot,
		FleetRev:    0,
		RegistryRev: 0,
	}).AnyTimes()
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil)
	rows := []TaskRow{
		stagedNavigationRow("a", "/alpha", 10, workstage.CategoryWaiting, 1),
		stagedNavigationRow("b", "/alpha", 7, workstage.CategoryActive, 1),
		stagedNavigationRow("c", "/alpha", 4, workstage.CategoryActive, 0),
		stagedNavigationRow("d", "/alpha", 8, workstage.CategoryResearch, 0),
		stagedNavigationRow("e", "/alpha", 9, "", 0),
		stagedNavigationRow("f", "/alpha", 11, workstage.CategoryOnHold, 0),
		stagedNavigationRow("g", "/bravo", 8, workstage.CategoryActive, 0),
		stagedNavigationRow("h", "/alpha", 2, workstage.CategoryOnHold, 0),
		stagedNavigationRow("i", "/alpha", 1, workstage.CategoryActive, 0),
	}
	rows[7].ArchivedAt, rows[8].ArchivedAt = mo.Some(time.UnixMilli(12)), mo.Some(time.UnixMilli(12))
	registry := CheckoutRegistry{
		Projects: []workspace.Project{{
			MemoryExcluded: false,
			Key:            "empty", Name: "Empty", RootPath: "/empty", GitCommonDir: mo.None[string](), Explicit: true,
			DisplayName: mo.None[string](), SetupScript: mo.None[string](), CreatedAtMs: 0, UpdatedAtMs: 0,
		}},
		Worktrees: nil,
	}
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{
		Tasks:    rows,
		Registry: registry,
	}, nil).Times(4)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(4)
	source.EXPECT().InspectLiveFaults().Return(nil).Times(4)
	source.EXPECT().ChatFaults().Return(nil).Times(4)
	query := web.TasksQuery{
		Archived:       false,
		ProjectSort:    web.ProjectSortLatestChat,
		TaskSort:       web.TaskSortStage,
		ParkedLast:     false,
		StageFilter:    web.StageFilter{},
		Project:        mo.None[string](),
		Checkout:       mo.None[string](),
		Search:         mo.None[string](),
		HideExternal:   false,
		ActiveWorkflow: false,
		Limit:          5,
		Offset:         0,
	}

	// Act and assert stage order, exact pre-page parked totals, and project recency independence.
	page, err := svc.ListTasks(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, []string{"c", "b", "d", "e", "a"}, taskIDs(page.Tasks))
	require.Equal(t, "c-stage", page.Tasks[0].WorkStage.OrEmpty().ID)
	require.Equal(t, []string{"alpha", "bravo", "Empty"}, projectNames(page.Projects))
	require.Equal(t, 6, page.Groups[0].Count)
	require.Equal(t, 1, page.Groups[0].WaitingCount)
	require.Equal(t, 1, page.Groups[0].OnHoldCount)
	require.True(t, page.HasMore)

	// Act and assert parked-last creation order pages the non-parked partition first.
	query.TaskSort, query.ParkedLast = web.TaskSortCreated, true
	page, err = svc.ListTasks(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, []string{"e", "d", "b", "c", "f"}, taskIDs(page.Tasks))

	// Act and assert the stage OR filter suppresses empty sections but not project choices or the text-only hint.
	query.StageFilter = web.StageFilter{
		StageIDs:        []string{"a-stage"},
		IncludeUnstaged: true,
	}
	query.Search = mo.Some("alpha")
	page, err = svc.ListTasks(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, []string{"e", "a"}, taskIDs(page.Tasks))
	require.Len(t, page.Groups, 1)
	require.Equal(t, 1, page.Groups[0].WaitingCount)
	require.Zero(t, page.Groups[0].OnHoldCount)
	require.Equal(t, []string{"alpha", "bravo", "Empty"}, projectNames(page.Projects))
	require.Equal(t, mo.Some(int32(2)), page.ArchiveMatches)

	// Act and assert Archive ignores task ordering preferences and retains stages.
	query.Archived, query.TaskSort, query.StageFilter = true, web.TaskSortStage, web.StageFilter{}
	page, err = svc.ListTasks(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, []string{"h", "i"}, taskIDs(page.Tasks))
	require.Equal(t, workstage.CategoryOnHold, page.Tasks[0].WorkStage.OrEmpty().Category)
}

// blankCheckoutObservations supplies one plain-directory result per requested path.
func blankCheckoutObservations(_ context.Context, paths []string) ([]workspace.CheckoutInfo, error) {
	return make([]workspace.CheckoutInfo, len(paths)), nil
}

// TestArchiveSearchHint counts matching archived cards even when no active cards match.
func TestArchiveSearchHint(t *testing.T) {
	t.Parallel()
	// Arrange different active and archived projects with one archived external search match.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	cut := FleetCut{
		BootID:      continuityBoot,
		FleetRev:    4,
		RegistryRev: 2,
	}
	probes := NewMockCheckoutInspector(ctrl)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations)
	noOutcome := mo.None[execution.Outcome]()
	rows := []TaskRow{
		navigationRow("a", "/active", chat.Ready, 3, 5, noOutcome),
		navigationRow("b", "/archive", "external", 2, 4, noOutcome),
		navigationRow("c", "/older", chat.Ready, 1, 3, noOutcome),
	}
	rows[1].ArchivedAt, rows[2].ArchivedAt = mo.Some(time.UnixMilli(7)), mo.Some(time.UnixMilli(6))
	gomock.InOrder(
		source.EXPECT().FleetCut().Return(cut),
		source.EXPECT().InspectLiveFaults().Return(nil),
		repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{
			Tasks:    slices.Clone(rows),
			Registry: CheckoutRegistry{},
		}, nil),
	)
	source.EXPECT().ChatFaults().Return(nil)
	// Act through active search with external cards hidden and a term only found in Archive.
	page, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{
			StageIDs:        []string{"unknown"},
			IncludeUnstaged: false,
		},
		Project:        mo.None[string](),
		Search:         mo.Some("ARCHIVE"),
		Checkout:       mo.None[string](),
		HideExternal:   true,
		ActiveWorkflow: false,
		Limit:          1,
		Offset:         0,
	})
	// Assert the hint and global count do not depend on active matches or page size.
	require.NoError(t, err)
	require.Empty(t, page.Tasks)
	require.True(t, page.HostUser.IsNone())
	require.Equal(t, cut.Format(), page.FleetCut)
	require.Equal(t, mo.Some(int32(1)), page.ArchiveMatches)
	require.EqualValues(t, 2, page.ArchivedCount)
	require.Len(t, page.Projects, 1)
}

// TestManagedSetupProjection verifies callers see structured setup without modifying durable observations.
func TestManagedSetupProjection(t *testing.T) {
	t.Parallel()

	// Arrange a pending setup and its settled result carrying an issued credential.
	const raw = `{"orchestrator_token":"fixture-secret","subagents":[{"name":"coder"}]}`
	item := chat.Item{
		ToolBackground:      false,
		InterruptedAnswerID: mo.None[string](),
		ToolID:              "setup",
		ToolSubject:         "",
		ToolServer:          "subfleet",
		ToolOutput:          raw,
		ToolArgs:            map[string]any{"cwd": "/repo"},
		ToolFailed:          false,
		Images:              nil,
		MessageID:           0,
		AttemptID:           1,
		ID:                  "setup",
		Text:                raw,
		CallID:              "",
		Tool:                "init",
		TargetID:            "",
		Diagnostic:          "",
		Delivery:            "",
		Delta:               false,
	}
	pending := web.TaskActivity{
		Outgoing:            mo.None[web.Outgoing](),
		OutgoingChange:      mo.None[web.OutgoingChange](),
		AttentionEligible:   false,
		ChildSettlement:     mo.None[web.ChildSettlement](),
		ToolArgLinks:        nil,
		FileLinks:           nil,
		Action:              mo.None[delegation.Action](),
		Seq:                 mo.None[int64](),
		Chat:                mo.Some(item),
		Cursor:              1,
		EndCursor:           mo.None[int64](),
		ToolPreview:         "",
		ToolPayloadDeferred: false,
		ToolAnchorCursor:    mo.None[int64](),
		CreatedAt:           time.Time{},
		CompletedAt:         mo.None[time.Time](),
		Kind:                execution.EventKind(execution.ToolCall),
		SessionID:           mo.None[string](),
		PromptNumber:        mo.None[int64](),
		Outcome:             mo.None[execution.Outcome](),
		StoppedBy:           mo.None[string](),
		Workflow:            mo.None[workflow.Event](),
		WorkflowCall:        mo.None[web.WorkflowCall](),
		Subagent:            mo.None[web.TranscriptSubagentCall](),
		Hidden:              false,
		Update:              false,
	}
	result := pending
	result.Cursor, result.Kind = 2, execution.EventKind(execution.ToolResult)

	// Act by projecting both phases through the shared timeline mapper.
	applyTaskProjection(&pending, attemptProjection{})
	applyTaskProjection(&result, attemptProjection{})

	// Assert the terminal credentials stay in source evidence and the call remains visible.
	require.Equal(t, "pending", pending.Subagent.MustGet().State)
	require.Equal(t, "/repo", pending.Subagent.MustGet().CWD)
	require.Empty(t, pending.Subagent.MustGet().InitSubagents)
	require.Equal(t, "succeeded", result.Subagent.MustGet().State)
	require.Equal(t, "coder", result.Subagent.MustGet().InitSubagents[0].Name)
	require.Empty(t, result.Subagent.MustGet().RawResult)
	require.Empty(t, result.Chat.MustGet().Text)
	require.False(t, result.Hidden)
	require.JSONEq(t, raw, item.Text)
}

// TestTaskCompactionStatus verifies active compaction takes precedence over historical outcomes.
func TestTaskCompactionStatus(t *testing.T) {
	t.Parallel()
	for _, outcome := range []execution.Outcome{execution.Failed, execution.Stopped} {
		// Arrange a ready managed chat with a prior terminal outcome.
		row := navigationRow("chat", "/project", chat.Ready, 1, 1, mo.Some(outcome))
		state := row.Chat.OrEmpty()
		state.Compaction = mo.Some("compaction")
		row.Chat = mo.Some(state)

		// Act by projecting the navigation card.
		card := taskCard(&row)

		// Assert the active status takes priority without replacing the outcome.
		require.Equal(t, workingStatus, card.Status)
		require.Equal(t, mo.Some(outcome), card.Outcome)
	}
}

// navigationRow supplies a task record with independently controlled timestamps and chat outcome.
func navigationRow(
	id, path, status string, created, latest int64, outcome mo.Option[execution.Outcome],
) TaskRow {
	managed := status != "external"
	state := chat.State{
		ContextUsage:        mo.None[execution.ContextUsage](),
		SessionUsage:        mo.None[execution.SessionUsage](),
		Stopping:            false,
		ID:                  id,
		Epoch:               0,
		Version:             execution.Version{},
		Status:              status,
		Delivery:            "",
		Outcome:             outcome,
		Diagnostic:          "",
		Blocked:             false,
		ClosedToCorrections: false,
		Controls:            chat.Controls{},
		Queue:               nil,
		Compaction:          mo.None[string](),
		Active:              mo.None[chat.Action](),
	}
	return TaskRow{
		WorktreeID:       mo.None[string](),
		ArchivedAt:       mo.None[time.Time](),
		Waiting:          false,
		Chat:             mo.TupleToOption(state, managed),
		ID:               id,
		Configuration:    mo.TupleToOption("Review", managed),
		Title:            mo.None[string](),
		Registered:       managed,
		CWD:              path,
		PhysicalCWD:      path,
		GitCommonDir:     "",
		Initiator:        "",
		Description:      "",
		ActiveCount:      0,
		CreatedAt:        time.UnixMilli(created),
		LatestActivityAt: time.UnixMilli(latest),
		Cursor:           0,
		Workflow:         mo.None[RunRow](),
		WorkStage:        mo.None[workstage.Stage](),
	}
}

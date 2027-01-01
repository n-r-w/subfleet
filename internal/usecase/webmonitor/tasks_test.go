//go:build !integration

package webmonitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/pkg/archivescope"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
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
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.Some("daemon-user"), probes, nil, nil, nil, nil)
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
			GroupMemberships: nil,
		}, nil)
		probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations)
		source.EXPECT().InspectLiveFaults().Return(nil)
		source.EXPECT().ChatFaults().Return(nil)
		// Act on full pages, a split group's opening or continuation, and an exact group boundary.
		page, err := svc.ListTasks(t.Context(), web.TasksQuery{
			Archived:    false,
			ProjectSort: tc.projectSort,
			TaskSort:    web.TaskSortCreated,
			ParkedLast:  false,
			StageFilter: web.StageFilter{},
			Project:     mo.None[string](),
			GroupFilter: projectgroup.Filter{},
			Search:      mo.None[string](),
			SearchMode:  web.TaskSearchAll,
			Limit:       tc.limit,
			Offset:      tc.offset,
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
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)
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
		Tasks:            rows,
		Registry:         registry,
		GroupMemberships: nil,
	}, nil).Times(4)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(4)
	source.EXPECT().InspectLiveFaults().Return(nil).Times(4)
	source.EXPECT().ChatFaults().Return(nil).Times(4)
	query := web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortStage,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.None[string](),
		SearchMode:  web.TaskSearchAll,
		Limit:       5,
		Offset:      0,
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
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)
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
			Tasks:            slices.Clone(rows),
			Registry:         CheckoutRegistry{},
			GroupMemberships: nil,
		}, nil),
	)
	source.EXPECT().ChatFaults().Return(nil)
	// Act through active search with a non-matching stage filter and a term only found in Archive.
	page, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{
			StageIDs:        []string{"unknown"},
			IncludeUnstaged: false,
		},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.Some("ARCHIVE"),
		SearchMode:  web.TaskSearchChats,
		Limit:       1,
		Offset:      0,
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
		NestedTools:         nil,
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

// TestTaskGroupFilteringAndSearchModes verifies group OR/ungrouped scoping, search modes, ranking,
// plain archive hints, board continuation predicates, archive fingerprints, and unfiltered activity.
func TestTaskGroupFilteringAndSearchModes(t *testing.T) {
	t.Parallel()
	// Arrange projects across groups, multi-group membership, an empty registered project, and an ungrouped task.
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
		FleetRev:    1,
		RegistryRev: 1,
	}).AnyTimes()
	source.EXPECT().InspectLiveFaults().Return(nil).AnyTimes()
	source.EXPECT().ChatFaults().Return(nil).AnyTimes()
	source.EXPECT().BackgroundProgress(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(mo.None[chat.BackgroundProgress]()).AnyTimes()
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).AnyTimes()
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)

	authKey := projectid.Key("", "/auth-service")
	payKey := projectid.Key("", "/payments")
	opsKey := projectid.Key("", "/ops-tools")
	ungrpKey := projectid.Key("", "/scratch")

	payAuthChat := stagedNavigationRow("pay-auth", "/payments", 10, workstage.CategoryActive, 0)
	payAuthChat.Title = mo.Some("Fix auth bug")
	opsOtherChat := stagedNavigationRow("ops-other", "/ops-tools", 9, workstage.CategoryActive, 0)
	opsOtherChat.Title = mo.Some("Rotate keys")
	opsAuthTitle := stagedNavigationRow("ops-auth", "/ops-tools", 8, workstage.CategoryWaiting, 0)
	opsAuthTitle.Title = mo.Some("Check ops")
	ungrpRunning := navigationRow("ungrp-run", "/scratch", chat.Working, 7, 7, mo.None[execution.Outcome]())
	payArchived := stagedNavigationRow("pay-arch", "/payments", 6, workstage.CategoryActive, 0)
	payArchived.Title = mo.Some("Old auth ticket")
	payArchived.ArchivedAt = mo.Some(time.UnixMilli(20))
	ungrpArchived := stagedNavigationRow("ungrp-arch", "/scratch", 5, workstage.CategoryActive, 0)
	ungrpArchived.Title = mo.Some("Personal auth note")
	ungrpArchived.ArchivedAt = mo.Some(time.UnixMilli(21))

	rows := []TaskRow{payAuthChat, opsOtherChat, opsAuthTitle, ungrpRunning, payArchived, ungrpArchived}
	registry := CheckoutRegistry{
		Projects: []workspace.Project{
			{
				MemoryExcluded: false, Key: authKey, Name: "auth-service", RootPath: "/auth-service",
				GitCommonDir: mo.None[string](), Explicit: true, DisplayName: mo.None[string](),
				SetupScript: mo.None[string](), CreatedAtMs: 0, UpdatedAtMs: 0,
			},
			{
				MemoryExcluded: false, Key: payKey, Name: "payments", RootPath: "/payments",
				GitCommonDir: mo.None[string](), Explicit: true, DisplayName: mo.None[string](),
				SetupScript: mo.None[string](), CreatedAtMs: 0, UpdatedAtMs: 0,
			},
			{
				MemoryExcluded: false, Key: opsKey, Name: "ops-tools", RootPath: "/ops-tools",
				GitCommonDir: mo.None[string](), Explicit: true, DisplayName: mo.None[string](),
				SetupScript: mo.None[string](), CreatedAtMs: 0, UpdatedAtMs: 0,
			},
		},
		Worktrees: nil,
	}
	memberships := map[string][]string{
		authKey: {"grp_work"},
		payKey:  {"grp_work", "grp_infra"},
		opsKey:  {"grp_infra"},
	}
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ []FaultOverride) (TaskNavigation, error) {
			return TaskNavigation{
				Tasks:            slices.Clone(rows),
				Registry:         registry,
				GroupMemberships: memberships,
			}, nil
		},
	).AnyTimes()

	workFilter := projectgroup.Filter{
		GroupIDs:         []string{"grp_work"},
		IncludeUngrouped: false,
	}
	orFilter := projectgroup.Filter{
		GroupIDs:         []string{"grp_work", "grp_infra"},
		IncludeUngrouped: false,
	}
	ungrpFilter := projectgroup.Filter{
		GroupIDs:         nil,
		IncludeUngrouped: true,
	}

	// Act in All mode scoped to Work with search "auth".
	allWork, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: workFilter,
		Search:      mo.Some("auth"),
		SearchMode:  web.TaskSearchAll,
		Limit:       20,
		Offset:      0,
	})
	// Assert direct project match auth-service ranks ahead of chat-only payments, archive hint and fingerprint are scoped,
	// and daemon-wide activity still reports the out-of-scope running chat.
	require.NoError(t, err)
	require.Equal(
		t,
		[]string{authKey, payKey},
		lo.Map(allWork.Groups, func(g web.TaskGroup, _ int) string { return g.Key }),
	)
	require.Equal(t, []string{"pay-auth"}, taskIDs(allWork.Tasks))
	require.EqualValues(t, 1, allWork.ArchivedCount)
	require.Equal(t, mo.Some(int32(1)), allWork.ArchiveMatches)
	require.Equal(
		t,
		mo.Some(archivescope.Fingerprint([]string{"pay-arch"})),
		allWork.ArchiveScopeFingerprint,
	)
	require.Equal(t, 1, allWork.Activity.RunningChats)
	require.Equal(t, []string{"ungrp-run"}, []string{allWork.Activity.Items[0].ID})

	// Act in Projects mode searching "ops" with a stage filter matching zero ops-tools cards.
	projectsOnly, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{
			StageIDs:        []string{"nonexistent"},
			IncludeUnstaged: false,
		},
		Project:     mo.None[string](),
		GroupFilter: orFilter,
		Search:      mo.Some("ops"),
		SearchMode:  web.TaskSearchProjects,
		Limit:       20,
		Offset:      0,
	})
	// Assert Projects mode keeps matched visible registered projects even with zero stage matches
	// and excludes non-matching projects.
	require.NoError(t, err)
	require.Empty(t, projectsOnly.Tasks)
	require.Equal(
		t,
		[]string{opsKey},
		lo.Map(projectsOnly.Groups, func(g web.TaskGroup, _ int) string { return g.Key }),
	)

	// Act in Chats mode searching "auth" across Work+Infra.
	chatsOnly, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: orFilter,
		Search:      mo.Some("auth"),
		SearchMode:  web.TaskSearchChats,
		Limit:       20,
		Offset:      0,
	})
	// Assert Chats mode excludes zero-chat auth-service and project-name-only matches,
	// returning only chat metadata matches.
	require.NoError(t, err)
	require.Equal(t, []string{"pay-auth"}, taskIDs(chatsOnly.Tasks))
	require.Equal(t, []string{payKey}, lo.Map(chatsOnly.Groups, func(g web.TaskGroup, _ int) string { return g.Key }))

	// Act in Chats mode searching "payments" (a project name, not chat metadata) while Archive has matching project name.
	chatsProjectNoise, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: workFilter,
		Search:      mo.Some("payments"),
		SearchMode:  web.TaskSearchChats,
		Limit:       20,
		Offset:      0,
	})
	// Assert active Chats search excludes project-name matches while ArchiveMatches uses the plain Archive predicate.
	require.NoError(t, err)
	require.Empty(t, chatsProjectNoise.Tasks)
	require.Equal(t, mo.Some(int32(1)), chatsProjectNoise.ArchiveMatches)

	// Act with board focused continuation (Project set) searching "ops-tools" (project name) on ops-tools.
	boardCont, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.Some(opsKey),
		GroupFilter: orFilter,
		Search:      mo.Some("Check ops"),
		SearchMode:  web.TaskSearchAll,
		Limit:       20,
		Offset:      0,
	})
	// Assert focused continuation applies exact per-card matchesTask predicate rather than project-level fallback.
	require.NoError(t, err)
	require.Equal(t, []string{"ops-auth"}, taskIDs(boardCont.Tasks))

	// Act with Ungrouped filter.
	ungroupedPage, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: ungrpFilter,
		Search:      mo.None[string](),
		SearchMode:  web.TaskSearchAll,
		Limit:       20,
		Offset:      0,
	})
	// Assert only ungrouped projects and archived counts appear.
	require.NoError(t, err)
	require.Equal(
		t,
		[]string{ungrpKey},
		lo.Map(ungroupedPage.Projects, func(p web.TaskProject, _ int) string { return p.Key }),
	)
	require.Equal(t, []string{"ungrp-run"}, taskIDs(ungroupedPage.Tasks))
	require.EqualValues(t, 1, ungroupedPage.ArchivedCount)
	require.Equal(
		t,
		mo.Some(archivescope.Fingerprint([]string{"ungrp-arch"})),
		ungroupedPage.ArchiveScopeFingerprint,
	)

	// Act without a group filter to verify global ArchiveScopeFingerprint spans every archived root.
	unscopedPage, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{
			StageIDs:        nil,
			IncludeUnstaged: false,
		},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.None[string](),
		SearchMode:  web.TaskSearchAll,
		Limit:       20,
		Offset:      0,
	})

	// Assert global list emits the deterministic fingerprint across all archived roots regardless of group.
	require.NoError(t, err)
	require.EqualValues(t, 2, unscopedPage.ArchivedCount)
	require.Equal(
		t,
		mo.Some(archivescope.Fingerprint([]string{"pay-arch", "ungrp-arch"})),
		unscopedPage.ArchiveScopeFingerprint,
	)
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
		StoppedBy:           mo.None[string](),
		Diagnostic:          "",
		Blocked:             false,
		ClosedToCorrections: false,
		Controls:            chat.Controls{},
		Queue:               nil,
		Compaction:          mo.None[string](),
		Active:              mo.None[chat.Action](),
		ConfiguredSelection: mo.None[chat.Selection](),
		LaunchFailed:        false,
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

// TestCanRefreshChatModelsDetailProjection verifies RefreshCapability drives TaskSnapshot.CanRefreshModels and digest.
func TestCanRefreshChatModelsDetailProjection(t *testing.T) {
	t.Parallel()

	// Arrange a webmonitor service with a mock RefreshCapability and a managed task record with a frozen backend.
	ctrl := gomock.NewController(t)
	refresh := NewMockRefreshCapability(ctrl)
	svc := New(nil, nil, nil, nil, "", mo.None[string](), nil, nil, nil, nil, refresh)
	row := navigationRow("orch-1", "/repo", chat.Ready, 100, 100, mo.None[execution.Outcome]())
	backend := config.Backend{
		Driver:    driver.CodexAppServer,
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	record := TaskRecord{
		Task:      row,
		Backend:   mo.Some(backend),
		Sessions:  nil,
		Workflows: nil,
	}
	refresh.EXPECT().CanRefreshChatModels(row.Chat.MustGet(), backend).Return(true)

	// Act by evaluating refresh capability and comparing metadata digests with false vs true.
	got := svc.canRefreshChatModels(record)
	cut := FleetCut{
		BootID:      "boot",
		RegistryRev: 1,
		FleetRev:    0,
	}
	digestFalse, err := computeTaskMetadataDigest(
		cut, record, mo.None[chat.BackgroundProgress](), mo.None[string](), nil, nil, false, false,
	)
	require.NoError(t, err)
	digestTrue, err := computeTaskMetadataDigest(
		cut, record, mo.None[chat.BackgroundProgress](), mo.None[string](), nil, nil, false, true,
	)
	require.NoError(t, err)

	// Assert RefreshCapability result is surfaced and changes the task metadata digest.
	require.True(t, got)
	require.NotEqual(t, digestFalse, digestTrue)
}

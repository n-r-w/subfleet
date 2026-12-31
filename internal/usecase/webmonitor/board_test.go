//go:build !integration

package webmonitor

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// TestBoardProjection checks active scope, category counts, continuations, search and lane pagination.
func TestBoardProjection(t *testing.T) {
	t.Parallel()
	// Arrange two staged projects, one unstaged-only project, and a registered empty project.
	ctrl := gomock.NewController(t)
	repo, source, probes := NewMockSessionQueryRepository(
		ctrl,
	), NewMockSessionSource(
		ctrl,
	), NewMockCheckoutInspector(
		ctrl,
	)
	svc := New(
		repo,
		source,
		nil,
		NewMockFileGrantIssuer(ctrl),
		"/home/operator",
		mo.None[string](),
		probes,
		nil,
		nil,
		nil,
		nil,
	)
	rows := []TaskRow{
		stagedNavigationRow("a", "/alpha", 10, workstage.CategoryWaiting, 1),
		stagedNavigationRow("c", "/alpha", 8, workstage.CategoryWaiting, 0),
		stagedNavigationRow("b", "/alpha", 8, workstage.CategoryWaiting, 0),
		stagedNavigationRow("u", "/alpha", 12, "", 0),
		stagedNavigationRow("v", "/bravo", 20, "", 0),
		stagedNavigationRow("d", "/charlie", 4, workstage.CategoryActive, 0),
		stagedNavigationRow("archived", "/delta", 30, workstage.CategoryOnHold, 0),
	}
	rows[6].ArchivedAt = mo.Some(time.UnixMilli(40))
	navigation := TaskNavigation{
		Tasks: rows,
		Registry: CheckoutRegistry{
			Projects: []workspace.Project{
				{
					MemoryExcluded: true,
					Key:            "empty",
					Name:           "Empty",
					RootPath:       "/empty",
					GitCommonDir:   mo.None[string](),
					Explicit:       true,
					DisplayName:    mo.None[string](),
					SetupScript:    mo.None[string](),
					CreatedAtMs:    0,
					UpdatedAtMs:    0,
				},
			},
			Worktrees: nil,
		},
		GroupMemberships: nil,
	}
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(navigation, nil).Times(6)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(6)
	source.EXPECT().InspectLiveFaults().Return(nil).Times(6)
	source.EXPECT().ChatFaults().Return(nil).Times(6)
	query := web.BoardQuery{
		Search:          mo.None[string](),
		Project:         mo.None[string](),
		GroupFilter:     projectgroup.Filter{},
		ProjectSort:     web.ProjectSortLatestChat,
		IncludeUnstaged: true,
		CellLimit:       mo.Some(2),
		LaneLimit:       1,
		LaneOffset:      0,
	}

	// Act and assert initial choices and totals include all matching active tasks before slicing.
	view, err := svc.GetBoard(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, mo.Some("/home/operator"), view.HomePath)
	require.Equal(t, 3, view.TotalLanes)
	require.True(t, view.HasMoreLanes)
	require.Equal(t, 2, view.Counts.Unstaged)
	require.Equal(t, 3, view.Counts.Staged[workstage.CategoryWaiting])
	require.Equal(t, 1, view.Counts.Staged[workstage.CategoryActive])
	require.Zero(t, view.Counts.Staged[workstage.CategoryOnHold])
	require.Equal(t, []string{"bravo", "alpha", "charlie"}, projectNames(view.Projects))
	require.Len(t, view.Lanes, 1)
	require.Equal(t, "bravo", view.Lanes[0].Project.Name)
	require.Equal(t, 1, view.Lanes[0].Unstaged.OrEmpty().Total)

	// Act by hiding unstaged work and assert counts stay complete, with compact lane offsets.
	query.IncludeUnstaged = false
	view, err = svc.GetBoard(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, 2, view.TotalLanes)
	require.Equal(t, 2, view.Counts.Unstaged)
	require.Equal(t, 1, view.Lanes[0].Counts.Unstaged)
	require.True(t, view.Lanes[0].Unstaged.IsNone())
	require.Equal(t, "alpha", view.Lanes[0].Project.Name)
	cell := view.Lanes[0].Staged[workstage.CategoryWaiting]
	require.Equal(t, 3, cell.Total)
	require.True(t, cell.HasMore)
	require.Equal(t, []string{"c", "b"}, taskIDs(cell.Tasks))
	query.LaneOffset = 1
	view, err = svc.GetBoard(t.Context(), query)
	require.NoError(t, err)
	require.False(t, view.HasMoreLanes)
	require.Equal(t, "charlie", view.Lanes[0].Project.Name)

	// Act by focusing Alpha with a search that only matches Bravo; the focused choice remains.
	query.Project, query.Search = mo.Some(view.Projects[1].Key), mo.Some(" BRAVO ")
	view, err = svc.GetBoard(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, []string{"bravo", "alpha"}, projectNames(view.Projects))
	require.Empty(t, view.Lanes)
	require.Zero(t, view.Counts.Unstaged)

	// Act and assert a matching focused project restricts counts but not project choices.
	query.Search, query.LaneOffset = mo.None[string](), 0
	view, err = svc.GetBoard(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, 1, view.TotalLanes)
	require.Equal(t, 1, view.Counts.Unstaged)
	require.Equal(t, 3, view.Counts.Staged[workstage.CategoryWaiting])
	require.Equal(t, []string{"bravo", "alpha", "charlie"}, projectNames(view.Projects))

	// Act and assert a registered empty project remains available for focus as well.
	query.Project, query.Search = mo.Some("empty"), mo.Some("absent")
	view, err = svc.GetBoard(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, []string{"Empty"}, projectNames(view.Projects))
	require.Empty(t, view.Lanes)
	for _, project := range view.Projects {
		require.Equal(t, project.Key == "empty", project.MemoryExcluded)
	}
}

// TestBoardProjectionErrors preserves navigation and checkout errors rather than returning a partial board.
func TestBoardProjectionErrors(t *testing.T) {
	t.Parallel()
	// Arrange failure at each boundary of the navigation read.
	ctrl := gomock.NewController(t)
	repo, source, probes := NewMockSessionQueryRepository(
		ctrl,
	), NewMockSessionSource(
		ctrl,
	), NewMockCheckoutInspector(
		ctrl,
	)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)
	failure := errors.New("unavailable")
	source.EXPECT().InspectLiveFaults().Return(nil).Times(2)
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{}, failure)
	// Act and assert repository failures propagate.
	_, err := svc.GetBoard(t.Context(), web.BoardQuery{})
	require.ErrorIs(t, err, failure)
	rows := []TaskRow{stagedNavigationRow("a", "/alpha", 10, workstage.CategoryWaiting, 1)}
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{
		Tasks:            rows,
		Registry:         CheckoutRegistry{},
		GroupMemberships: nil,
	}, nil)
	probes.EXPECT().InspectCheckouts(t.Context(), []string{"/alpha"}).Return(nil, failure)
	// Act and assert checkout failures likewise propagate.
	_, err = svc.GetBoard(t.Context(), web.BoardQuery{})
	require.ErrorIs(t, err, failure)
}

// TestBoardGroupScopingAndFocusFallback verifies board group filtering,
// out-of-scope focus clearing, and in-scope focus retention.
func TestBoardGroupScopingAndFocusFallback(t *testing.T) {
	t.Parallel()
	// Arrange active tasks in Work and Personal projects.
	ctrl := gomock.NewController(t)
	repo, source, probes := NewMockSessionQueryRepository(
		ctrl,
	), NewMockSessionSource(
		ctrl,
	), NewMockCheckoutInspector(
		ctrl,
	)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)
	workKey := projectid.Key("", "/work")
	personalKey := projectid.Key("", "/personal")
	navigation := TaskNavigation{
		Tasks: []TaskRow{
			stagedNavigationRow("w1", "/work", 10, workstage.CategoryActive, 0),
			stagedNavigationRow("p1", "/personal", 20, workstage.CategoryWaiting, 0),
		},
		Registry: CheckoutRegistry{},
		GroupMemberships: map[string][]string{
			workKey:     {"grp_work"},
			personalKey: {"grp_personal"},
		},
	}
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(navigation, nil).Times(2)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(2)
	source.EXPECT().InspectLiveFaults().Return(nil).Times(2)
	source.EXPECT().ChatFaults().Return(nil).Times(2)

	// Act with focus on Personal while GroupFilter restricts to Work.
	fallback, err := svc.GetBoard(t.Context(), web.BoardQuery{
		Search:  mo.None[string](),
		Project: mo.Some(personalKey),
		GroupFilter: projectgroup.Filter{
			GroupIDs:         []string{"grp_work"},
			IncludeUngrouped: false,
		},
		ProjectSort:     web.ProjectSortLatestChat,
		IncludeUnstaged: true,
		CellLimit:       mo.Some(20),
		LaneLimit:       30,
		LaneOffset:      0,
	})
	// Assert out-of-scope focus is ignored and omitted from projects so Work lanes render immediately.
	require.NoError(t, err)
	require.Equal(t, []string{"work"}, projectNames(fallback.Projects))
	require.Equal(t, 1, fallback.TotalLanes)
	require.Equal(t, 1, fallback.Counts.Staged[workstage.CategoryActive])
	require.Zero(t, fallback.Counts.Staged[workstage.CategoryWaiting])

	// Act with focus on Work and a non-matching search inside Work scope.
	inScopeZero, err := svc.GetBoard(t.Context(), web.BoardQuery{
		Search:  mo.Some("absent"),
		Project: mo.Some(workKey),
		GroupFilter: projectgroup.Filter{
			GroupIDs:         []string{"grp_work"},
			IncludeUngrouped: false,
		},
		ProjectSort:     web.ProjectSortLatestChat,
		IncludeUnstaged: true,
		CellLimit:       mo.Some(20),
		LaneLimit:       30,
		LaneOffset:      0,
	})
	// Assert in-scope focus stays in projects even when zero cards match search.
	require.NoError(t, err)
	require.Equal(t, []string{"work"}, projectNames(inScopeZero.Projects))
	require.Empty(t, inScopeZero.Lanes)
	require.Zero(t, inScopeZero.TotalLanes)
}

// TestBoardFallbackCellLimitDefaults verifies that discarding an out-of-group focus applies
// the overview cell default (20) rather than the focused default (100), while preserving explicit limits.
func TestBoardFallbackCellLimitDefaults(t *testing.T) {
	t.Parallel()
	// Arrange 21 active Work tasks and 1 Personal task.
	ctrl := gomock.NewController(t)
	repo, source, probes := NewMockSessionQueryRepository(
		ctrl,
	), NewMockSessionSource(
		ctrl,
	), NewMockCheckoutInspector(
		ctrl,
	)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), probes, nil, nil, nil, nil)
	workKey := projectid.Key("", "/work")
	personalKey := projectid.Key("", "/personal")
	tasks := make([]TaskRow, 0, 22)
	for i := range 21 {
		tasks = append(
			tasks,
			stagedNavigationRow(fmt.Sprintf("w%02d", i), "/work", int64(i+1), workstage.CategoryActive, 0),
		)
	}
	tasks = append(tasks, stagedNavigationRow("p1", "/personal", 100, workstage.CategoryActive, 0))
	navigation := TaskNavigation{
		Tasks:    tasks,
		Registry: CheckoutRegistry{},
		GroupMemberships: map[string][]string{
			workKey:     {"grp_work"},
			personalKey: {"grp_personal"},
		},
	}
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(navigation, nil).Times(3)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(3)
	source.EXPECT().InspectLiveFaults().Return(nil).Times(3)
	source.EXPECT().ChatFaults().Return(nil).Times(3)
	workFilter := projectgroup.Filter{
		GroupIDs:         []string{"grp_work"},
		IncludeUngrouped: false,
	}

	// Act with omitted cell_limit and stale out-of-group focus.
	staleFocus, err := svc.GetBoard(t.Context(), web.BoardQuery{
		Search:          mo.None[string](),
		Project:         mo.Some(personalKey),
		GroupFilter:     workFilter,
		ProjectSort:     web.ProjectSortLatestChat,
		IncludeUnstaged: true,
		CellLimit:       mo.None[int](),
		LaneLimit:       30,
		LaneOffset:      0,
	})
	// Assert fallback overview cell uses the 20-card overview default and reports HasMore.
	require.NoError(t, err)
	require.Len(t, staleFocus.Lanes, 1)
	require.Len(t, staleFocus.Lanes[0].Staged[workstage.CategoryActive].Tasks, 20)
	require.True(t, staleFocus.Lanes[0].Staged[workstage.CategoryActive].HasMore)

	// Act with explicit cell_limit=100 and stale out-of-group focus.
	explicitLimit, err := svc.GetBoard(t.Context(), web.BoardQuery{
		Search:          mo.None[string](),
		Project:         mo.Some(personalKey),
		GroupFilter:     workFilter,
		ProjectSort:     web.ProjectSortLatestChat,
		IncludeUnstaged: true,
		CellLimit:       mo.Some(100),
		LaneLimit:       30,
		LaneOffset:      0,
	})
	// Assert explicit cell_limit is honored even after dropping focus.
	require.NoError(t, err)
	require.Len(t, explicitLimit.Lanes[0].Staged[workstage.CategoryActive].Tasks, 21)
	require.False(t, explicitLimit.Lanes[0].Staged[workstage.CategoryActive].HasMore)

	// Act with omitted cell_limit and in-scope Work focus.
	inScopeFocus, err := svc.GetBoard(t.Context(), web.BoardQuery{
		Search:          mo.None[string](),
		Project:         mo.Some(workKey),
		GroupFilter:     workFilter,
		ProjectSort:     web.ProjectSortLatestChat,
		IncludeUnstaged: true,
		CellLimit:       mo.None[int](),
		LaneLimit:       30,
		LaneOffset:      0,
	})
	// Assert retained in-scope focus still gets the 100-card focused default.
	require.NoError(t, err)
	require.Len(t, inScopeFocus.Lanes[0].Staged[workstage.CategoryActive].Tasks, 21)
	require.False(t, inScopeFocus.Lanes[0].Staged[workstage.CategoryActive].HasMore)
}

func stagedNavigationRow(id, path string, created int64, category workstage.Category, order int) TaskRow {
	row := navigationRow(id, path, chat.Ready, created, created, mo.None[execution.Outcome]())
	row.WorkStage = mo.TupleToOption(workstage.Stage{
		ID:        id + "-stage",
		Name:      id,
		Category:  category,
		SortOrder: order,
	}, category.Valid())
	return row
}

func projectNames(projects []web.TaskProject) []string {
	return lo.Map(projects, func(p web.TaskProject, _ int) string { return p.Name })
}

func taskIDs(tasks []web.Task) []string {
	return lo.Map(tasks, func(task web.Task, _ int) string { return task.ID })
}

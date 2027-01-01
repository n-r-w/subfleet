//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// TestBoardRoute checks request defaults and bounds and the optional unstaged cell on the wire.
func TestBoardRoute(t *testing.T) {
	t.Parallel()
	// Arrange a bounded projection, one with an unstaged cell and one without.
	monitor := NewMockMonitorUsecase(gomock.NewController(t))
	svc := New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := t.Context()
	counts := BoardCategoryCounts{
		Staged:   map[workstage.Category]int{workstage.CategoryWaiting: 3},
		Unstaged: 4,
	}
	base := BoardView{
		HomePath:     mo.Some("/home/user"),
		Counts:       counts,
		Projects:     nil,
		Lanes:        nil,
		TotalLanes:   2,
		HasMoreLanes: true,
	}
	const path = "/api/v1/web/board"
	for _, tc := range []struct {
		query string
		input BoardQuery
	}{
		{"", BoardQuery{
			Search:          mo.None[string](),
			Project:         mo.None[string](),
			GroupFilter:     projectgroup.Filter{},
			ProjectSort:     ProjectSortLatestChat,
			IncludeUnstaged: true,
			CellLimit:       mo.None[int](),
			LaneLimit:       30,
			LaneOffset:      0,
		}},
		{"?project=demo&include_unstaged=false", BoardQuery{
			Search:          mo.None[string](),
			Project:         mo.Some("demo"),
			GroupFilter:     projectgroup.Filter{},
			ProjectSort:     ProjectSortLatestChat,
			IncludeUnstaged: false,
			CellLimit:       mo.None[int](),
			LaneLimit:       30,
			LaneOffset:      0,
		}},
		{
			"?q=bug&project_sort=name&cell_limit=9&lane_limit=2&lane_offset=1&group=grp_b&group=ungrouped&group=grp_a",
			BoardQuery{
				Search:  mo.Some("bug"),
				Project: mo.None[string](),
				GroupFilter: projectgroup.Filter{
					GroupIDs:         []string{"grp_a", "grp_b"},
					IncludeUngrouped: true,
				},
				ProjectSort:     ProjectSortName,
				IncludeUnstaged: true,
				CellLimit:       mo.Some(9),
				LaneLimit:       2,
				LaneOffset:      1,
			},
		},
	} {
		view := base
		view.Lanes = []BoardLane{{Project: TaskProject{}, Counts: counts, Staged: map[workstage.Category]BoardCell{
			workstage.CategoryWaiting: {Tasks: []Task{{}}, Total: 3, HasMore: true},
		}, Unstaged: mo.TupleToOption(BoardCell{
			Tasks:   nil,
			Total:   4,
			HasMore: true,
		}, tc.input.IncludeUnstaged)}}
		monitor.EXPECT().GetBoard(ctx, tc.input).Return(view, nil)
		// Act and assert the emitted controls and count payload.
		rec := stageRequest(t, svc, http.MethodGet, path+tc.query, "")
		require.Equal(t, http.StatusOK, rec.Code)
		var result webapi.WebBoardResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Equal(t, 3, result.Counts.Waiting)
		require.Equal(t, 4, result.Counts.Unstaged)
		require.True(t, result.HasMoreLanes)
		require.Equal(t, 2, result.TotalLanes)
		require.Len(t, result.Lanes, 1)
		require.Equal(t, tc.input.IncludeUnstaged, result.Lanes[0].Unstaged != nil)
		require.Len(t, result.Lanes[0].Waiting.Tasks, 1)
		require.True(t, result.Lanes[0].Waiting.HasMore)
	}
	// Act through the invalid parameter paths and assert no monitor call is made.
	for _, query := range []string{
		"?cell_limit=201", "?lane_limit=0", "?lane_offset=-1", "?project_sort=invalid", "?group=%20",
	} {
		require.Equal(t, http.StatusBadRequest, stageRequest(t, svc, http.MethodGet, path+query, "").Code)
	}
	// Arrange a failed projection, then act and assert the diagnosis reaches the caller.
	failure := errors.New("board unavailable")
	monitor.EXPECT().GetBoard(ctx, gomock.Any()).Return(BoardView{}, failure)
	assertStageError(t, stageRequest(t, svc, http.MethodGet, path, ""), 500, failure)
}

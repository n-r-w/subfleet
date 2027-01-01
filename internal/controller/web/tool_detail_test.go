//go:build !integration

package web

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestTaskActivityDetailResponse preserves preview and argument presence in the strict response writer.
func TestTaskActivityDetailResponse(t *testing.T) {
	t.Parallel()
	for _, args := range []map[string]any{nil, {}} {
		// Arrange successful reads with and without optional fields.
		var preview string
		if args != nil {
			preview = "result"
		}
		monitor := NewMockMonitorUsecase(gomock.NewController(t))
		s := New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		kind := execution.EventKind(execution.ToolResult)
		monitor.EXPECT().GetTaskActivityDetail(gomock.Any(), "task", int64(3)).Return(TaskActivityDetail{
			NestedTools:    nil,
			ResolvedCursor: 2,
			Kind:           kind,
			CompletedAt:    mo.None[time.Time](),
			ToolSubject:    "",
			ToolPreview:    preview,
			ToolArgs:       args,
			ToolArgLinks:   nil,
			Text:           "result",
			Error:          "",
			ToolFailed:     false,
			ToolBackground: false,
		}, nil)

		// Act through the handler and the generated strict writer.
		recorder := stageRequest(t, s, http.MethodGet, "/api/v1/web/tasks/task/activity/3", "")

		// Assert the resolved identity, output, and exact preview and argument presence.
		require.Equal(t, http.StatusOK, recorder.Code)
		want := `{"kind":"tool_result","resolved_cursor":2,"text":"result"}`
		if args != nil {
			want = `{"kind":"tool_result","resolved_cursor":2,"text":"result","tool_args":{},"tool_preview":"result"}`
		}
		require.JSONEq(t, want, recorder.Body.String())
	}
}

// TestSessionEntryDetailResponse checks preview mapping and HTTP statuses for invalid coordinates and failed reads.
func TestSessionEntryDetailResponse(t *testing.T) {
	t.Parallel()
	// Arrange a missing tool, a failed read, and a successful result at valid coordinates.
	monitor := NewMockMonitorUsecase(gomock.NewController(t))
	s := New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	monitor.EXPECT().
		GetSessionEntryDetail(gomock.Any(), "session", int64(2), 0).
		Return(SessionEntryDetail{}, ErrUnknownSession)
	readErr := errors.New("history read failed")
	monitor.EXPECT().GetSessionEntryDetail(gomock.Any(), "session", int64(2), 1).Return(SessionEntryDetail{}, readErr)
	monitor.EXPECT().GetSessionEntryDetail(gomock.Any(), "session", int64(2), 2).Return(SessionEntryDetail{
		NestedTools:    nil,
		ToolState:      "succeeded",
		CompletedAt:    mo.None[time.Time](),
		Subject:        "",
		ToolPreview:    "short label",
		ToolArgs:       nil,
		Result:         "full output",
		Detail:         "",
		ToolBackground: false,
	}, nil)
	const path = "/api/v1/sessions/session/entries/2"

	// Act with malformed coordinates.
	missingSlot := stageRequest(t, s, http.MethodGet, path, "")
	negativeSlot := stageRequest(t, s, http.MethodGet, path+"?slot=-1", "")

	// Assert both coordinates are rejected without a read.
	require.Equal(t, http.StatusBadRequest, missingSlot.Code)
	require.Equal(t, http.StatusBadRequest, negativeSlot.Code)

	// Act with valid coordinates for each read outcome.
	missing := stageRequest(t, s, http.MethodGet, path+"?slot=0", "")
	failed := stageRequest(t, s, http.MethodGet, path+"?slot=1", "")
	found := stageRequest(t, s, http.MethodGet, path+"?slot=2", "")

	// Assert the original error is retained and the preview is distinct from full output.
	require.Equal(t, http.StatusNotFound, missing.Code)
	require.Equal(t, http.StatusInternalServerError, failed.Code)
	require.Contains(t, failed.Body.String(), readErr.Error())
	require.Equal(t, http.StatusOK, found.Code)
	require.JSONEq(
		t,
		`{"tool_state":"succeeded","tool_preview":"short label","result":"full output"}`,
		found.Body.String(),
	)
}

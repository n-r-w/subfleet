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

// TestTaskActivityDetailResponse preserves missing vs explicitly empty arguments in the strict response writer.
func TestTaskActivityDetailResponse(t *testing.T) {
	t.Parallel()
	for _, args := range []map[string]any{nil, {}} {
		// Arrange two successful reads with different argument presence.
		monitor := NewMockMonitorUsecase(gomock.NewController(t))
		s := New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		kind := execution.EventKind(execution.ToolResult)
		monitor.EXPECT().GetTaskActivityDetail(gomock.Any(), "task", int64(3)).Return(TaskActivityDetail{
			ResolvedCursor: 2,
			Kind:           kind,
			CompletedAt:    mo.None[time.Time](),
			ToolSubject:    "",
			ToolArgs:       args,
			ToolArgLinks:   nil,
			Text:           "result",
			Error:          "",
			ToolFailed:     false,
			ToolBackground: false,
		}, nil)

		// Act through the handler and the generated strict writer.
		recorder := stageRequest(t, s, http.MethodGet, "/api/v1/web/tasks/task/activity/3", "")

		// Assert the resolved identity, output, and exact JSON presence.
		require.Equal(t, http.StatusOK, recorder.Code)
		want := `{"kind":"tool_result","resolved_cursor":2,"text":"result"}`
		if args != nil {
			want = `{"kind":"tool_result","resolved_cursor":2,"text":"result","tool_args":{}}`
		}
		require.JSONEq(t, want, recorder.Body.String())
	}
}

// TestSessionEntryDetailResponse checks that invalid coordinates are rejected and read failures map to HTTP errors.
func TestSessionEntryDetailResponse(t *testing.T) {
	t.Parallel()
	// Arrange a mock for a missing tool and a failing history read at valid coordinates.
	monitor := NewMockMonitorUsecase(gomock.NewController(t))
	s := New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	monitor.EXPECT().
		GetSessionEntryDetail(gomock.Any(), "session", int64(2), 0).
		Return(SessionEntryDetail{}, ErrUnknownSession)
	readErr := errors.New("history read failed")
	monitor.EXPECT().GetSessionEntryDetail(gomock.Any(), "session", int64(2), 1).Return(SessionEntryDetail{}, readErr)
	const path = "/api/v1/sessions/session/entries/2"

	// Act and assert each slot outcome, including the original read error.
	for _, suffix := range []string{"", "?slot=-1"} {
		invalid := stageRequest(t, s, http.MethodGet, path+suffix, "")
		require.Equal(t, http.StatusBadRequest, invalid.Code)
	}
	missing := stageRequest(t, s, http.MethodGet, path+"?slot=0", "")
	require.Equal(t, http.StatusNotFound, missing.Code)
	failed := stageRequest(t, s, http.MethodGet, path+"?slot=1", "")
	require.Equal(t, http.StatusInternalServerError, failed.Code)
	require.Contains(t, failed.Body.String(), readErr.Error())
}

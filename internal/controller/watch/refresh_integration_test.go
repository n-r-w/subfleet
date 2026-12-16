//go:build integration

package watch

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestIndependentRefresh verifies a blocked session list cannot delay scoped workflow discovery in Bubble Tea.
func TestIndependentRefresh(t *testing.T) {
	t.Parallel()
	// Arrange a mocked watch Session whose ListSessions blocks while runs succeed and errors fail then recover.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	blocked := make(chan struct{})
	retry := make(chan struct{})

	ctrl := gomock.NewController(t)
	session := NewMockSession(ctrl)
	session.EXPECT().PhysicalCWD().Return("/project").AnyTimes()
	session.EXPECT().ListSessions(gomock.Any()).DoAndReturn(func(callCtx context.Context) ([]viewdata.Session, error) {
		close(blocked)
		<-callCtx.Done()
		return nil, callCtx.Err()
	}).AnyTimes()
	session.EXPECT().ListRuns(gomock.Any()).DoAndReturn(func(callCtx context.Context) ([]viewdata.WorkflowRun, error) {
		select {
		case <-blocked:
		case <-callCtx.Done():
			return nil, callCtx.Err()
		}
		return []viewdata.WorkflowRun{{
			RunID:          "standalone",
			WorkflowID:     "outsideGit",
			StageID:        "",
			StageSummary:   mo.None[string](),
			Status:         viewdata.WorkflowRunActive,
			Revision:       0,
			Initiator:      "",
			Agent:          mo.None[string](),
			OrchestratorID: mo.None[string](),
			SessionID:      mo.None[string](),
			SuccessorID:    mo.None[string](),
			Description:    mo.None[string](),
			CWD:            "",
			PhysicalCWD:    "",
			GitCommonDir:   mo.None[string](),
			Events:         nil,
			CreatedAt:      time.Time{},
			UpdatedAt:      time.Time{},
		}}, nil
	}).AnyTimes()
	session.EXPECT().ListErrors(gomock.Any()).DoAndReturn(
		func(callCtx context.Context) ([]viewdata.WorkflowError, error) {
			select {
			case <-blocked:
			case <-callCtx.Done():
				return nil, callCtx.Err()
			}
			select {
			case <-retry:
				return []viewdata.WorkflowError{{
					OccurredAt:  time.Time{},
					Operation:   "save",
					Message:     "no delegation",
					Initiator:   mo.None[string](),
					PhysicalCWD: mo.None[string](),
					RunID:       mo.None[string](),
					SessionID:   mo.None[string](),
				}}, nil
			default:
				return nil, errors.New("HTTP 500: window unavailable")
			}
		},
	).AnyTimes()

	colors, err := theme.Select(theme.Default)
	require.NoError(t, err)
	m := newModel(ctx, session, colors)

	// Act by allowing recovery only after the terminal reports the failed query.
	failed := false
	program := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutSignalHandler(), tea.WithoutRenderer(), tea.WithWindowSize(100, 25),
		tea.WithFilter(func(view tea.Model, msg tea.Msg) tea.Msg {
			frame := ansi.Strip(view.View().Content)
			if !failed && strings.Contains(frame, "window unavailable") && strings.Contains(frame, "errors: !") {
				failed = true
				close(retry)
			}
			if strings.Contains(frame, "outsideGit") && strings.Contains(frame, "errors: 1") {
				return tea.Quit()
			}
			return msg
		}))
	_, err = program.Run()

	// Assert both summaries recovered while the session reply was still blocked.
	require.NoError(t, err)
	require.True(t, failed)
	require.NotContains(t, ansi.Strip(m.View().Content), "window unavailable")
	require.Contains(t, ansi.Strip(m.View().Content), "outsideGit")
	require.Contains(t, ansi.Strip(m.View().Content), "errors: 1")
}

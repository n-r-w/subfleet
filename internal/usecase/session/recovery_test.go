//go:build !integration

package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestRestoreUnobservableTurnCommitsBeforeReturning verifies that a startup caller cannot see an unfinished stdio turn.
func TestRestoreUnobservableTurnCommitsBeforeReturning(t *testing.T) {
	t.Parallel()
	// Arrange a committed accepted turn whose driver is unavailable.
	repo := NewMockSessionRepository(gomock.NewController(t))
	service := New(repo, nil, nil, nil)
	view := state.View{
		ID:          "sf-8",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "accepted task",
		Status:      state.Running,
		LastSeq:     13,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	}
	started := time.Unix(100, 0)
	saved := SavedLaunch{
		Request: LaunchRequest{
			ID:          view.ID,
			PhysicalCWD: "/project",
			Agent:       view.Agent,
			Depth:       1,
			Epoch:       0,
			BackendID:   "native",
			Observation: "",
		},
		Prepared:       PreparedLaunch{},
		IdleTTLSeconds: 30,
		PromptNumber:   2,
		CleanupBlocked: false,
	}
	original := errors.New("saved launch diagnostic")
	record := RecoveryRecord{
		View:        view,
		Saved:       saved,
		Runtime:     "",
		Pending:     state.InputSent,
		Interrupted: false,
		StartedAt:   started,
		IdleSince:   started,
		LaunchError: original,
	}
	repo.EXPECT().ReadRecovery(gomock.Any()).Return([]RecoveryRecord{record}, nil)
	var current, candidate TurnUpdate
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, update TurnUpdate, following ...TurnUpdate) error {
			current, candidate = update, following[0]
			return nil
		},
	)

	// Act by reconciling the durable record with no inherited process.
	err := service.Restore(t.Context())

	// Assert startup failed the original turn and recorded the candidate separately in the same commit.
	require.NoError(t, err)
	require.Equal(t, state.TurnFinished, current.Event)
	require.Equal(t, int64(2), current.PromptNumber)
	require.Equal(t, view.LastSeq+1, current.View.LastSeq)
	require.Equal(t, started, current.StartedAt)
	require.Equal(t, state.Error, current.View.Status)
	require.Equal(t, state.Failed, current.View.Outcome.OrEmpty())
	require.False(t, current.View.Failure.OrEmpty().Uncertain)
	require.Contains(t, current.View.Failure.OrEmpty().Message, original.Error())
	require.Equal(t, state.SubmissionFailed, candidate.Event)
	require.Equal(t, int64(2), candidate.PromptNumber)
	require.Equal(t, int64(3), candidate.EventPromptNumber)
	require.Equal(t, view.LastSeq+2, candidate.View.LastSeq)
	require.True(t, candidate.SubmissionFailure.OrEmpty().Uncertain)
	require.Empty(t, service.resident)
}

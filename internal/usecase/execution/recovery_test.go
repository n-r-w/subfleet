//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestRestoreUnobservableTurnCommitsBeforeReturning checks that startup settles the turn and pending input.
func TestRestoreUnobservableTurnCommitsBeforeReturning(t *testing.T) {
	t.Parallel()
	// Arrange a committed accepted turn whose driver is unavailable.
	repo := NewMockSessionRepository(gomock.NewController(t))
	service := New(repo, nil, nil, nil, nil, newPublisher(t), nil)
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-8",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  13,
			AttemptID: 1,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      13,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "accepted task",
	}
	started := time.Unix(100, 0)
	saved := SavedLaunch{
		Accepted: true,
		Request: LaunchRequest{
			ID:          view.ID,
			PhysicalCWD: "/project",
			Agent:       view.Agent,
			Depth:       1,
			Epoch:       0,
			AttemptID:   0,
			BackendID:   "native",

			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Prepared:       PreparedLaunch{},
		Backend:        "local",
		Initiator:      "pi",
		GitCommonDir:   mo.None[string](),
		Model:          "",
		Thinking:       "",
		IdleTTLSeconds: 30,
		PromptNumber:   2,
	}
	original := errors.New("saved launch diagnostic")
	record := RecoveryRecord{
		PendingRunID: mo.None[string](),
		View:         view,
		Saved:        saved,

		StartedAt: started,

		LaunchError: original,
	}
	repo.EXPECT().ReadRecovery(gomock.Any()).Return([]RecoveryRecord{record}, nil)
	var current, candidate TurnUpdate
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, update TurnUpdate, following ...TurnUpdate) (int64, error) {
			current, candidate = update, following[0]
			return view.LastSeq + 2, nil
		},
	)

	// Act by reconciling the durable record with no inherited process.
	err := service.Restore(t.Context())

	// Assert startup failed the original turn and recorded the candidate separately in the same commit.
	require.NoError(t, err)
	require.Equal(t, execution.TurnFinished, current.Event)
	require.Equal(t, AssignmentClearPending, current.Assignment)
	require.Equal(t, int64(2), current.PromptNumber)
	require.Equal(t, view.Version.Revision+1, current.View.Version.Revision)
	require.Equal(t, started, current.StartedAt)
	require.Equal(t, execution.Error, current.View.Status)
	require.Equal(t, execution.Failed, current.View.Outcome.OrEmpty())
	require.False(t, current.View.Failure.OrEmpty().Uncertain)
	require.ErrorContains(t, current.View.Failure.OrEmpty(), original.Error())
	require.ErrorIs(t, current.View.Failure.OrEmpty(), original)
	require.ErrorIs(t, candidate.SubmissionFailure.OrEmpty(), original)
	require.Equal(t, execution.SubmissionFailed, candidate.Event)
	require.Equal(t, execution.Uncertain, candidate.View.Attempt)
	require.Equal(t, AssignmentKeep, candidate.Assignment)
	require.Equal(t, int64(2), candidate.PromptNumber)
	require.Equal(t, int64(3), candidate.EventPromptNumber)
	require.Equal(t, view.Version.Revision+2, candidate.View.Version.Revision)
	require.True(t, candidate.SubmissionFailure.OrEmpty().Uncertain)
	require.Empty(t, service.resident)
}

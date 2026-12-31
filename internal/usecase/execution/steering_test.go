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

// TestQueuedStopKeepsTerminalPayloadsSeparate verifies that a cleanup fault belongs to the right events.
func TestQueuedStopKeepsTerminalPayloadsSeparate(t *testing.T) {
	t.Parallel()
	// Arrange an active turn, an acknowledged but undelivered candidate, and a distinct close failure.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 2,
		},
		Attempt:      execution.Queued,
		LastSeq:      5,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, repo, _ := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "queued stop",
	})
	a.startReply = nil
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	started := time.Unix(1, 0)
	a.startedAt = started
	retiring := a.epoch
	stop := newCommand(stopCommand, "")
	closeErr := errors.New("fixture failed to close the owned process")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, prior TurnUpdate, following ...TurnUpdate) (int64, error) {
			// Assert one ordered batch with each prompt's own reason and event payload.
			require.Len(t, following, 1)
			candidate := following[0]
			require.Equal(t, execution.TurnFinished, prior.Event)
			require.Equal(t, int64(6), prior.View.Version.Revision)
			require.Equal(t, int64(1), prior.PromptNumber)
			require.Equal(t, prior.PromptNumber, prior.EventPromptNumber)
			require.Equal(t, execution.Stopped, prior.View.Outcome.OrEmpty())
			require.EqualError(t, prior.Detail, closeErr.Error())
			require.ErrorIs(t, prior.Detail, closeErr)
			require.Equal(t, started, prior.StartedAt)
			require.Equal(t, execution.SteeringFailed, candidate.Event)
			require.Equal(t, AssignmentClearPending, candidate.Assignment)
			require.Equal(t, int64(7), candidate.View.Version.Revision)
			require.Equal(t, int64(2), candidate.PromptNumber)
			require.Equal(t, candidate.PromptNumber, candidate.EventPromptNumber)
			require.Equal(t, execution.Failed, candidate.View.Outcome.OrEmpty())
			failure := candidate.View.Failure.OrEmpty()
			require.Equal(t, delegation.CodeSteeringUnconfirmed, failure.Code)
			require.True(t, failure.Uncertain)
			require.False(t, failure.MayHaveEffects)
			require.EqualError(t, failure, delegation.SteeringUnconfirmed+"\n"+closeErr.Error())
			require.ErrorIs(t, failure, closeErr)
			require.NoError(t, candidate.Detail)
			require.True(t, candidate.StartedAt.IsZero())
			require.Equal(t, prior.At, candidate.At)
			return 7, nil
		},
	)
	// Act on Stop with a late delivery for an older attempt in the drain and a real cleanup error.
	a.dispatch(t.Context(), nil, stop)
	a.finishRelease(t.Context(), workerResult{
		attemptID: a.view.Version.AttemptID,
		epoch:     retiring,
		handle:    nil,
		released:  true,
		drained:   []DriverEvent{NewBarrierEvent(SteeringDelivered, retiring).ForAttempt(1)},
		err:       nil,
		closeErr:  closeErr,
	})
	// Assert the existing stop response retains the original close error and final outcome.
	outcome, err := stop.wait(t.Context())
	require.ErrorIs(t, err, closeErr)
	require.NotErrorIs(t, err, ErrStaleHandle)
	require.Equal(t, execution.Failed, outcome)
}

// TestCanSubmitRejectsQueuedSteering verifies an undelivered steer blocks another send.
func TestCanSubmitRejectsQueuedSteering(t *testing.T) {
	t.Parallel()
	// Arrange an actor holding an acknowledged but undelivered steering input.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-9",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  1,
			AttemptID: 2,
		},
		Attempt:      execution.Queued,
		LastSeq:      1,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, _, _ := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "queued",
	})

	// Act by checking whether another send is safe to submit.
	err := a.canSubmit(sendCommand)

	// Assert the rejection identifies the preceding message as still pending.
	var rejection delegation.RejectionError
	require.ErrorAs(t, err, &rejection)
	require.Equal(t, delegation.PreviousMessagePending, rejection.Reason())
}

// TestQueuedSettlementPreservesNonResumableErrorStatus keeps error status when a non-resumable turn settles queued.
func TestQueuedSettlementPreservesNonResumableErrorStatus(t *testing.T) {
	t.Parallel()
	// Arrange a running actor with a queued steering input.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-19",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 2,
		},
		Attempt:      execution.Queued,
		LastSeq:      5,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, repo, _ := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "queued-poisoned",
	})

	cause := errors.New("conversation state corrupted")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, prior TurnUpdate, following ...TurnUpdate) (int64, error) {
			require.Len(t, following, 1)
			require.Equal(t, execution.Error, prior.View.Status)
			require.Equal(t, execution.CodeCorrupted, prior.View.Failure.OrEmpty().Code)
			require.Equal(t, execution.Error, following[0].View.Status)
			return 7, nil
		},
	)

	// Act by settling the active turn as non-resumable while a follow-up is queued.
	a.applyEvent(t.Context(), NewSettlementEvent(a.epoch, execution.Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      false,
		NonResumable: true,
	}))

	// Assert the committed session status stays error rather than downgrading to suspended.
	require.Equal(t, execution.Error, a.view.Status)
	require.Equal(t, execution.Uncertain, a.view.Attempt)
}

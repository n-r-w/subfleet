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

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestQueuedStopKeepsTerminalPayloadsSeparate verifies that a cleanup fault belongs to the right events.
func TestQueuedStopKeepsTerminalPayloadsSeparate(t *testing.T) {
	t.Parallel()
	// Arrange an active turn, an acknowledged but undelivered candidate, and a distinct close failure.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "queued stop",
		Status:      state.Running,
		Revision:    5,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	a.startReply = nil
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	a.queued, a.stopCanceled = true, true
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
			require.Equal(t, state.TurnFinished, prior.Event)
			require.Equal(t, int64(6), prior.View.Revision)
			require.Equal(t, int64(1), prior.PromptNumber)
			require.Equal(t, prior.PromptNumber, prior.EventPromptNumber)
			require.Equal(t, state.Stopped, prior.View.Outcome.OrEmpty())
			require.EqualError(t, prior.Detail, closeErr.Error())
			require.ErrorIs(t, prior.Detail, closeErr)
			require.Equal(t, started, prior.StartedAt)
			require.Equal(t, state.SteeringFailed, candidate.Event)
			require.Equal(t, AssignmentClearPending, candidate.Assignment)
			require.Equal(t, int64(7), candidate.View.Revision)
			require.Equal(t, int64(2), candidate.PromptNumber)
			require.Equal(t, candidate.PromptNumber, candidate.EventPromptNumber)
			require.Equal(t, state.Failed, candidate.View.Outcome.OrEmpty())
			failure := candidate.View.Failure.OrEmpty()
			require.Equal(t, codeSteeringUnconfirmed, failure.Code)
			require.True(t, failure.Uncertain)
			require.False(t, failure.MayHaveEffects)
			require.EqualError(t, failure, steeringUnconfirmed+"\n"+closeErr.Error())
			require.ErrorIs(t, failure, closeErr)
			require.NoError(t, candidate.Detail)
			require.True(t, candidate.StartedAt.IsZero())
			require.Equal(t, prior.At, candidate.At)
			return 7, nil
		},
	)
	// Act on the explicit stop and its worker result: interrupt succeeds but close reports a cause.
	a.dispatch(t.Context(), nil, stop)
	a.finishRelease(t.Context(), workerResult{
		epoch:    retiring,
		handle:   nil,
		released: true,
		drained:  nil,
		err:      nil,
		closeErr: closeErr,
	})
	// Assert the existing stop response retains the original close error and final outcome.
	outcome, err := stop.wait(t.Context())
	require.ErrorIs(t, err, closeErr)
	require.Equal(t, state.Failed, outcome)
}

// TestCanSubmitRejectsQueuedSteeringWithNeutralWording verifies queued steering rejection uses backend-neutral text.
func TestCanSubmitRejectsQueuedSteeringWithNeutralWording(t *testing.T) {
	t.Parallel()
	// Arrange an actor holding an acknowledged but undelivered steering input.
	a, _, _ := newFaultActor(t, state.View{
		ID:          "sf-9",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "queued",
		Status:      state.Running,
		Revision:    1,
		LastSeq:     1,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	a.queued = true

	// Act by checking whether another send is safe to submit.
	err := a.canSubmit(sendCommand)

	// Assert rejection preserves PreviousMessagePending with backend-neutral wording.
	require.Equal(
		t,
		state.PreviousMessagePending.WithCause(
			errors.New("the backend has not delivered the preceding steering input"),
		),
		err,
	)
	require.NotContains(t, err.Error(), "Pi")
}

// TestQueuedSettlementPreservesNonResumableErrorStatus keeps error status when a non-resumable turn settles queued.
func TestQueuedSettlementPreservesNonResumableErrorStatus(t *testing.T) {
	t.Parallel()
	// Arrange a running actor with a queued steering input.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-19",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "queued-poisoned",
		Status:      state.Running,
		Revision:    5,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	a.queued = true
	cause := errors.New("conversation state corrupted")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, prior TurnUpdate, following ...TurnUpdate) (int64, error) {
			require.Len(t, following, 1)
			require.Equal(t, state.Error, prior.View.Status)
			require.Equal(t, codeCorrupted, prior.View.Failure.OrEmpty().Code)
			require.Equal(t, state.Error, following[0].View.Status)
			return 7, nil
		},
	)

	// Act by settling the active turn as non-resumable while a follow-up is queued.
	a.applyEvent(t.Context(), NewSettlementEvent(a.epoch, Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      false,
		NonResumable: true,
	}))

	// Assert the committed session status stays error rather than downgrading to suspended.
	require.Equal(t, state.Error, a.view.Status)
	require.False(t, a.queued)
}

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

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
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
		func(_ context.Context, prior TurnUpdate, following ...TurnUpdate) error {
			// Assert one ordered batch with each prompt's own reason and event payload.
			require.Len(t, following, 1)
			candidate := following[0]
			require.Equal(t, state.TurnFinished, prior.Event)
			require.Equal(t, int64(6), prior.View.LastSeq)
			require.Equal(t, int64(1), prior.PromptNumber)
			require.Equal(t, prior.PromptNumber, prior.EventPromptNumber)
			require.Equal(t, state.Stopped, prior.View.Outcome.OrEmpty())
			require.Equal(t, closeErr.Error(), prior.Detail)
			require.Equal(t, started, prior.StartedAt)
			require.Equal(t, state.SteeringFailed, candidate.Event)
			require.Equal(t, int64(7), candidate.View.LastSeq)
			require.Equal(t, int64(2), candidate.PromptNumber)
			require.Equal(t, candidate.PromptNumber, candidate.EventPromptNumber)
			require.Equal(t, state.Failed, candidate.View.Outcome.OrEmpty())
			require.Equal(t, state.FailureError{
				Code:           codeSteeringUnconfirmed,
				Message:        steeringUnconfirmed + "\n" + closeErr.Error(),
				Uncertain:      true,
				MayHaveEffects: false,
			}, candidate.View.Failure.OrEmpty())
			require.Empty(t, candidate.Detail)
			require.True(t, candidate.StartedAt.IsZero())
			require.Equal(t, prior.At, candidate.At)
			return nil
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
	require.Equal(t,
		mcp.PreviousMessagePending.WithCause(errors.New("the backend has not delivered the preceding steering input")),
		err,
	)
	require.NotContains(t, err.Error(), "Pi")
}

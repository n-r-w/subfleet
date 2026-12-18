//go:build !integration

package delegation

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestPromptOwnership distinguishes queue insertion, confirmed steering and undelivered input.
func TestPromptOwnership(t *testing.T) {
	t.Parallel()
	// Arrange the reserved first prompt.
	reserved := View{
		State:       execution.Reserve("sf-7"),
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "steering",
	}

	// Act on initial acceptance and queue the candidate.
	running, number, event := reserved.AcceptPrompt(1)
	queued, ok := running.QueueSteering(number)

	// Assert the candidate has a distinct number but does not own the active result.
	require.Equal(t, execution.Starting, reserved.Status)
	require.Equal(t, reserved.ID, running.ID)
	require.Equal(t, reserved.LocalID, running.LocalID)
	require.Equal(t, execution.TurnAccepted, event)
	require.Equal(t, int64(1), number)
	require.True(t, ok)
	require.Equal(t, int64(2), queued)
	require.True(t, running.Outcome.IsNone())

	// Act on delivery before the prior turn settles.
	steered, next, event := running.AcceptPrompt(number)

	// Assert delivery transfers the same candidate into the active run.
	require.Equal(t, execution.TurnSteered, event)
	require.Equal(t, queued, next)
	require.Equal(t, execution.Running, steered.Status)

	// Act instead on a prior answer without a delivery confirmation.
	prior := running
	prior.State = running.Settle(execution.Settlement{
		Response:     "prior",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	})
	cause := errors.New("lost confirmation")
	candidate, event := prior.UnconfirmedSteering(cause)

	// Assert the parent cannot mistake the old answer for the new prompt's result.
	require.Equal(t, execution.SteeringFailed, event)
	require.Equal(t, execution.Failed, candidate.Outcome.OrEmpty())
	require.True(t, candidate.WaitResponse().IsNone())
	require.True(t, candidate.Failure.OrEmpty().Uncertain)
	require.ErrorIs(t, candidate.Failure.OrEmpty(), cause)
	require.Equal(t, "prior", prior.WaitResponse().OrEmpty())

	// Act on a new accepted follow-up instead of steering.
	followup, next, event := prior.AcceptPrompt(number)

	// Assert the next prompt clears the old answer only on acceptance.
	require.Equal(t, execution.TurnAccepted, event)
	require.Equal(t, queued, next)
	require.True(t, followup.Response.IsNone())
	require.True(t, followup.Outcome.IsNone())
}

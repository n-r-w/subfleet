//go:build !integration

package delegation

import (
	"errors"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestPromptOwnership distinguishes queue insertion, confirmed steering and undelivered input.
func TestPromptOwnership(t *testing.T) {
	t.Parallel()
	// Arrange the reserved first prompt.
	reserved := View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       execution.Reserve("sf-7"),
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "steering",
	}

	// Act on initial acceptance and queue the candidate.
	running, number, event := reserved.AcceptPrompt(1)
	steering := running
	steering.State = steering.Admit()
	queued, ok := steering.QueueSteering(number)
	steering.Attempt = execution.Queued

	// Assert the candidate has a distinct number but does not own the active result.
	require.Equal(t, execution.Starting, reserved.Status)
	require.Equal(t, reserved.ID, running.ID)
	require.Equal(t, reserved.LocalID, running.LocalID)
	require.Equal(t, execution.TurnAccepted, event)
	require.Equal(t, int64(1), number)
	require.True(t, ok)
	require.Equal(t, int64(2), queued)
	require.True(t, running.Outcome.IsNone())
	require.True(t, reserved.ResultAttempt.IsNone())
	require.Equal(t, mo.Some(running.Version.AttemptID), running.ResultAttempt)
	require.Equal(t, running.ResultAttempt, steering.ResultAttempt)

	// Act on delivery before the prior turn settles.
	steered, next, event := steering.AcceptPrompt(number)

	// Assert delivery transfers the same candidate into the active run.
	require.Equal(t, execution.Acknowledged, steered.Attempt)
	require.Equal(t, steering.Version.AttemptID, steered.Version.AttemptID)
	require.Equal(t, execution.TurnSteered, event)
	require.Equal(t, queued, next)
	require.Equal(t, execution.Running, steered.Status)
	require.Equal(t, mo.Some(steering.Version.AttemptID), steered.ResultAttempt)
	require.False(t, steered.Delivered)
	require.False(t, steered.CandidateDelivered)

	// Act instead on a prior answer without a delivery confirmation.
	answer := execution.Settlement{
		Response:     "prior",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}
	cause := errors.New("lost confirmation")
	unconfirmed := steering
	unconfirmed.State = steering.Settle(answer)
	candidate, event := unconfirmed.UnconfirmedSteering(cause)

	// Assert the parent cannot mistake the old answer for the new prompt's result.
	require.Equal(t, execution.Uncertain, candidate.Attempt)
	require.Equal(t, execution.SteeringFailed, event)
	require.Equal(t, execution.Failed, candidate.Outcome.OrEmpty())
	require.Equal(t, mo.Some(steering.Version.AttemptID), candidate.ResultAttempt)
	require.True(t, candidate.DeliverableForWait())
	require.True(t, candidate.WaitResponse().IsNone())
	require.True(t, candidate.Failure.OrEmpty().Uncertain)
	require.ErrorIs(t, candidate.Failure.OrEmpty(), cause)
	require.Equal(t, "prior", unconfirmed.WaitResponse().OrEmpty())

	// Act on a new accepted follow-up instead of steering.
	followup := running
	followup.State = running.Settle(answer).Admit()

	// Assert admission preserves the stored answer while shadowing it in the current projection.
	followup.Delivered = true
	require.Equal(t, "prior", followup.WaitResponse().OrEmpty())
	require.True(t, followup.Current().ResultAttempt.IsNone())
	require.False(t, followup.Current().Delivered)
	require.Greater(t, followup.Version.AttemptID, running.Version.AttemptID)
	require.Equal(t, execution.Preparing, followup.Attempt)

	// Act when that attempt is acknowledged.
	followup, next, event = followup.AcceptPrompt(number)

	// Assert the next prompt clears the old answer only on acceptance.
	require.Equal(t, execution.TurnAccepted, event)
	require.Equal(t, queued, next)
	require.True(t, followup.Response.IsNone())
	require.True(t, followup.Outcome.IsNone())
	require.Equal(t, mo.Some(followup.Version.AttemptID), followup.ResultAttempt)
	require.False(t, followup.Delivered)
}

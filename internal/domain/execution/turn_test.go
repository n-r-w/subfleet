//go:build !integration

package execution

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRetainedWork separates idle residency from cleanup obligations.
func TestRetainedWork(t *testing.T) {
	t.Parallel()
	require.False(t, HasRetainedWork(Idle, true, false))
	require.False(t, HasRetainedWork(Error, false, false))
	require.True(t, HasRetainedWork(Error, true, false))
	require.True(t, HasRetainedWork(Idle, false, true))
}

// TestSettlementOutcome gives interruption precedence over a simultaneous error.
func TestSettlementOutcome(t *testing.T) {
	t.Parallel()
	// Arrange a terminal observation.
	var result Settlement
	// Act and assert classification as failure and interruption evidence arrives.
	require.Equal(t, Completed, result.Outcome())
	result.Failure = errors.New("interrupted")
	require.Equal(t, Failed, result.Outcome())
	result.Stopped = true
	require.Equal(t, Stopped, result.Outcome())
}

// TestTerminalPrecedence keeps an observed result authoritative through interruption and loss.
func TestTerminalPrecedence(t *testing.T) {
	t.Parallel()
	// Arrange an accepted turn and a later competing failure.
	reserved := Reserve("sf-7")
	running := reserved.BeginTurn()
	cause := errors.New("lost process")
	failure := Acknowledged.Failure(CodeTurn, cause)

	// Act on a successful empty answer followed by a late failure.
	completed := running.Settle(Settlement{})
	late := completed.Fail(Error, failure)

	// Assert the empty answer is still a completed result, not a missing response.
	require.Equal(t, Completed, late.Outcome.OrEmpty())
	require.True(t, late.Response.IsSome())
	require.True(t, late.Failure.IsNone())
	require.Equal(t, Running, running.Status)

	// Act when an explicit interrupt drains that answer before a synthetic stop.
	drained := completed.Stop(Suspended)

	// Assert cleanup cannot turn an already observed result into a stop.
	require.Equal(t, completed, drained)

	// Act on an explicit stop reported alongside a terminal diagnostic.
	stopped := running.Settle(Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      true,
		NonResumable: true,
	})

	// Assert the stop takes precedence over that diagnostic.
	require.Equal(t, Stopped, stopped.Outcome.OrEmpty())
	require.True(t, stopped.Failure.IsNone())

	// Act before initial acknowledgment when an input might already have been delivered.
	reserved.Attempt = Dispatching
	pending := reserved.Stop(Error)

	// Assert the stop preserves delivery uncertainty without claiming a response.
	require.Equal(t, Canceled, pending.Attempt)
	require.Equal(t, Stopped, pending.Outcome.OrEmpty())
	require.True(t, pending.Failure.OrEmpty().Uncertain)
	require.True(t, pending.Response.IsNone())
}

// TestAttemptFailure distinguishes a possibly delivered input from launch and acknowledged failures.
func TestAttemptFailure(t *testing.T) {
	t.Parallel()
	// Arrange a failure in each delivery phase.
	cause := errors.New("lost connection")

	// Act on the same loss before, during and after dispatch.
	before := Preparing.Failure(CodeTurn, cause)
	during := Dispatching.Failure(CodeTurn, cause)
	after := Acknowledged.Failure(CodeTurn, cause)

	// Assert only the pending write is uncertain, and the original cause remains available.
	require.False(t, before.Uncertain)
	require.True(t, during.Uncertain)
	require.ErrorIs(t, during, cause)
	require.False(t, after.Uncertain)

	// Act when the driver supplies explicit delivery evidence after crossing the barrier.
	refusal := Dispatching.SubmissionFailure(CodeRefused, cause)
	handled := Dispatching.SubmissionFailure(CodePromptHandled, cause)

	// Assert refusal and handling are both certain but only handling may have effects.
	require.Equal(t, Refused, refusal.Disposition())
	require.Equal(t, Uncertain, during.Disposition())
	require.False(t, refusal.Uncertain)
	require.False(t, refusal.MayHaveEffects)
	require.False(t, handled.Uncertain)
	require.True(t, handled.MayHaveEffects)
}

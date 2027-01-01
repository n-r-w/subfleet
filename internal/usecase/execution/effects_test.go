//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// barrier returns the decision seen by a driver waiting for one attempt-scoped event.
func barrier(t *testing.T, a *actor, kind DriverEventKind, id int64) error {
	t.Helper()
	ev := NewBarrierEvent(kind, a.epoch).ForAttempt(id)
	a.applyEvent(t.Context(), ev)
	return <-ev.Ack
}

// TestPreparationBarriers checks the lifetime of launch, binding and input permissions.
func TestPreparationBarriers(t *testing.T) {
	t.Parallel()
	// Arrange a cold candidate on a fresh handle, before any input.
	view := coldView()
	view.State = view.Admit()
	a, repo, _ := newFaultActor(t, view)
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
		return u.Event == execution.InputSent && u.View.Attempt == execution.Dispatching && u.EventPromptNumber == 2
	}))

	// Act and assert: neither a stale candidate nor a premature acknowledgment can commit.
	for _, kind := range []DriverEventKind{
		PrepareEffect, LaunchBound, BackendSessionBound,
		InputSent, GuidedInputSent, SubmissionRejected,
	} {
		require.ErrorIs(t, barrier(t, a, kind, 1), ErrStaleHandle)
	}
	require.ErrorIs(t, barrier(t, a, TurnAccepted, 2), ErrStaleHandle)
	require.ErrorIs(t, barrier(t, a, DispatchEffect, 2), ErrStaleHandle)
	require.NoError(t, barrier(t, a, PrepareEffect, 2))

	// Act and assert: the single dispatch closes the preparation window and cannot be repeated.
	require.NoError(t, barrier(t, a, GuidedInputSent, 2))
	require.NoError(t, barrier(t, a, DispatchEffect, 2))
	require.ErrorIs(t, barrier(t, a, DispatchEffect, 1), ErrStaleHandle)
	for _, kind := range []DriverEventKind{PrepareEffect, InputSent, GuidedInputSent, RetryInput} {
		require.ErrorIs(t, barrier(t, a, kind, 2), ErrStaleHandle)
	}
}

// TestDispatchEffectPendingStop checks authorization after the first input write has been admitted.
func TestDispatchEffectPendingStop(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		pending mo.Option[commandKind]
		want    error
	}{
		{name: "empty", pending: mo.None[commandKind](), want: nil},
		{name: "stop", pending: mo.Some(stopCommand), want: ErrStaleHandle},
		{name: "lifecycle stop", pending: mo.Some(lifecycleStopCommand), want: ErrStaleHandle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a dispatching turn with no durable branch exclusion.
			view := coldView()
			view.State = execution.Reserve(view.ID)
			view.Attempt = execution.Dispatching
			a, _, _ := newFaultActor(t, view)
			stops := NewMockStopRepository(gomock.NewController(t))
			stops.EXPECT().Fenced(t.Context(), view.ID).Return(nil)
			a.manager.managed.services.Stops = stops
			if kind, ok := tc.pending.Get(); ok {
				a.pending = append(a.pending, newCommand(kind, ""))
			}

			// Act by requesting permission for the next input write.
			err := barrier(t, a, DispatchEffect, view.Version.AttemptID)

			// Assert any pending stop denies the grant.
			require.ErrorIs(t, err, tc.want)
		})
	}
}

// TestRetryOwnership follows the accepted instruction across refusals, queueing and delivery.
func TestRetryOwnership(t *testing.T) {
	t.Parallel()
	// Arrange a first acknowledgment and two follow-ups on the same handle.
	view := coldView()
	view.State = execution.Reserve(view.ID)
	view.Attempt = execution.Dispatching
	a, repo, reply := newFaultActor(t, view)
	ctrl := gomock.NewController(t)
	handle, flows := NewMockAgentHandle(ctrl), NewMockWorkflowSupport(ctrl)
	a.handle, a.manager.workflows = handle, flows
	flows.EXPECT().Guidance(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(2)
	handle.EXPECT().Submit(gomock.Any(), Input{
		Trailing:  nil,
		AttemptID: 2,
		Images:    nil,
		Text:      "refused",
		Frozen:    "",
		Context:   "",
	}, true)
	handle.EXPECT().Submit(gomock.Any(), Input{
		Trailing:  nil,
		AttemptID: 3,
		Images:    nil,
		Text:      "queued",
		Frozen:    "",
		Context:   "",
	}, true)
	a.saved.Request.Epoch = a.epoch
	jobs := make(chan func() workerResult, 1)
	repo.EXPECT().AdmitAttempt(gomock.Any(), gomock.Any(), int64(2), mo.None[string]()).Times(2)
	commit := func(kind execution.EventKind, number, attempt int64, phase execution.Attempt) *gomock.Call {
		return repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == kind && u.EventPromptNumber == number && u.View.Version.AttemptID == attempt &&
				u.View.Attempt == phase
		}))
	}
	fault := errors.New("retry write failed")
	gomock.InOrder(
		commit(execution.TurnAccepted, 1, 1, execution.Acknowledged),
		commit(execution.SubmissionFailed, 2, 2, execution.Refused),
		commit(execution.InputSent, 1, 2, execution.Refused),
		commit(execution.InputSent, 2, 3, execution.Dispatching),
		commit(execution.InputQueued, 2, 3, execution.Queued),
		commit(execution.InputSent, 1, 3, execution.Queued),
		commit(execution.TurnSteered, 2, 3, execution.Acknowledged),
		commit(execution.InputSent, 2, 3, execution.Acknowledged).Return(int64(0), fault),
	)

	// Act: refuse a candidate before dispatch, leaving the prior instruction active.
	require.NoError(t, barrier(t, a, TurnAccepted, 1))
	require.NoError(t, (<-reply).err)
	refused := newCommand(sendCommand, "refused")
	a.submit(t.Context(), jobs, refused)
	first := (<-jobs)()
	rejection := NewBarrierEvent(SubmissionRejected, a.epoch).ForAttempt(2)
	rejection.Cause = RefusalError{Cause: errors.New("unsupported")}
	a.applyEvent(t.Context(), rejection)

	// Assert only the accepted instruction can authorize further effects.
	require.NoError(t, <-rejection.Ack)
	a.finishSubmit(t.Context(), first)
	require.ErrorIs(t, (<-refused.reply).err, rejection.Cause)
	require.ErrorIs(t, barrier(t, a, RetryInput, 2), ErrStaleHandle)
	require.NoError(t, barrier(t, a, TurnEffect, 1))
	require.NoError(t, barrier(t, a, RetryInput, 1))
	require.ErrorIs(t, barrier(t, a, RefreshEvidence, 1), ErrStaleHandle)

	// Act: queue another candidate without transferring turn ownership.
	queued := newCommand(sendCommand, "queued")
	a.submit(t.Context(), jobs, queued)
	second := (<-jobs)()
	require.NoError(t, barrier(t, a, InputSent, 3))
	require.ErrorIs(t, barrier(t, a, TurnAccepted, 2), ErrStaleHandle)
	require.NoError(t, barrier(t, a, SteeringQueued, 3))
	a.finishSubmit(t.Context(), second)

	// Assert a stale delivery cannot steal the retry, even at the same prompt number.
	require.NoError(t, (<-queued.reply).err)
	require.ErrorIs(t, barrier(t, a, SteeringDelivered, 2), ErrStaleHandle)
	require.ErrorIs(t, barrier(t, a, RetryInput, 3), ErrStaleHandle)
	require.NoError(t, barrier(t, a, RetryInput, 1))

	// Act and assert: transfer on delivery, then fail the new owner's retry commit.
	require.NoError(t, barrier(t, a, SteeringDelivered, 3))
	require.ErrorIs(t, barrier(t, a, RetryInput, 1), ErrStaleHandle)
	old := NewBarrierEvent(RetryInput, a.epoch).ForAttempt(3)
	published := expectFault(t, a)
	require.ErrorIs(t, barrier(t, a, RetryInput, 3), fault)
	require.ErrorIs(t, (<-published).Failure.OrEmpty(), fault)
	a.applyEvent(t.Context(), old)
	require.ErrorIs(t, <-old.Ack, ErrStaleHandle)
}

// TestCancellationDuringBarrier denies authorization if Stop arrives during the durable write.
func TestCancellationDuringBarrier(t *testing.T) {
	t.Parallel()
	// Arrange a launch binding that commits after Stop enters the mailbox.
	view := coldView()
	view.State = view.Admit()
	a, repo, _ := newFaultActor(t, view)
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Do(func(context.Context, TurnUpdate, ...TurnUpdate) {
		a.pending = append(a.pending, newCommand(stopCommand, ""))
	})

	// Act while the driver waits for permission to launch.
	err := barrier(t, a, LaunchBound, 2)

	// Assert the committed binding does not grant permission after cancellation.
	require.ErrorIs(t, err, ErrStaleHandle)
	require.ErrorIs(t, barrier(t, a, PrepareEffect, 2), ErrStaleHandle)
	require.ErrorIs(t, barrier(t, a, InputSent, 2), ErrStaleHandle)
}

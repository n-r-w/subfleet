//go:build !integration

package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestCanceledAdmittedCommand distinguishes an unknown outcome from a rejected command.
func TestCanceledAdmittedCommand(t *testing.T) {
	t.Parallel()
	for kind, reason := range map[commandKind]state.RejectionReason{
		startCommand: state.StartOutcomeUnknown,
		sendCommand:  state.SendDeliveryUnknown,
		stopCommand:  state.StopOutcomeUnknown,
	} {
		// Arrange an admitted command that can complete after its caller disconnects.
		cmd := newCommand(kind, "follow-up")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		// Act by waiting for an acknowledgment that cannot arrive in time.
		outcome, err := cmd.wait(ctx)

		// Assert the operator retains the cause and the caller can identify uncertainty.
		require.Empty(t, outcome)
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, reason.WithCause(context.Canceled), err)
	}
}

// TestBlankSendKeepsItsOwnDiagnostic checks that input denial does not invent an underlying error.
func TestBlankSendKeepsItsOwnDiagnostic(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated owner with no session lookup expected.
	repo := NewMockSessionRepository(gomock.NewController(t))
	service := New(repo, nil, nil, nil, nil, newPublisher(t), nil)

	// Act by sending a whitespace-only follow-up.
	err := service.Send(t.Context(), "orch-1", "sf-1", " \t")

	// Assert the internal diagnostic is intact and there is no underlying error.
	require.EqualError(t, err, "message must not be blank")
	require.NoError(t, errors.Unwrap(err))
}

// TestStopColdPreservesOutcome verifies that release needs no valid launch data when no process remains.
func TestStopColdPreservesOutcome(t *testing.T) {
	t.Parallel()
	// Arrange a committed cold result and an unavailable launch record.
	repo := NewMockSessionRepository(gomock.NewController(t))
	queries := NewMockViewReader(gomock.NewController(t))
	service := New(repo, queries, nil, nil, nil, newPublisher(t), nil)
	view := state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Suspended,
		Revision:    8,
		LastSeq:     8,
		HasRuntime:  false,
		Outcome:     mo.Some(state.Completed),
		Response:    mo.Some("first"),
		Failure:     mo.None[state.FailureError](),
	}
	// Arrange an older read that races with the last actor's commit and eviction.
	stale := view
	stale.Revision--
	stale.LastSeq--
	stale.Outcome = mo.Some(state.Failed)
	stale.Response = mo.None[string]()
	a := newActor(service, view)
	service.resident[view.ID] = a
	gomock.InOrder(
		queries.EXPECT().ReadSessions(gomock.Any(), "orch-1", "sf-1").DoAndReturn(
			func(context.Context, string, string) ([]state.View, error) {
				require.True(t, a.evict(false))
				return []state.View{stale}, nil
			}),
		queries.EXPECT().ReadSessions(gomock.Any(), "orch-1", "sf-1").Return([]state.View{view}, nil),
	)
	// Act on an already released conversation.
	outcome, err := service.Stop(t.Context(), "orch-1", "sf-1")
	// Assert the committed result is still authoritative for stop.
	require.NoError(t, err)
	require.Equal(t, state.Completed, outcome)
}

// TestStopDrainRejectsObsoleteSettlement verifies that draining one handle cannot apply another handle's result.
func TestStopDrainRejectsObsoleteSettlement(t *testing.T) {
	t.Parallel()
	// Arrange an accepted turn and a drain containing an obsolete settlement before valid progress.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Running,
		Revision:    5,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	oldEpoch := a.epoch
	a.epoch = a.manager.epochs.Add(1)
	a.saved.Request.BackendID = "native"
	a.saved.Request.Epoch = a.epoch
	a.fenceHandle()
	stop := newCommand(stopCommand, "")
	a.release = &releaseRequest{
		reason:     releaseStop,
		reply:      stop.reply,
		loss:       nil,
		writeFault: nil,
	}
	progress := state.Progress{
		Kind:    state.Text,
		Text:    "partial output",
		Tool:    "",
		ToolID:  "",
		Subject: "",
		Args:    nil,
		Failed:  false,
	}
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.Output && reflect.DeepEqual(u.Progress, progress) && u.View.Revision == 6
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.View.Outcome.OrEmpty() == state.Stopped && u.View.Revision == 7
		})),
	)
	// Act on the drain and on a delayed commit barrier from the released handle.
	a.finishRelease(t.Context(), workerResult{
		epoch:    a.saved.Request.Epoch,
		handle:   nil,
		released: true,
		err:      nil,
		closeErr: nil,
		drained: []DriverEvent{
			NewSettlementEvent(oldEpoch, Settlement{
				Response:     "old answer",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
			}),
			NewOutputEvent(a.saved.Request.Epoch, progress),
		},
	})
	stale := NewBarrierEvent(InputSent, oldEpoch)
	a.applyEvent(t.Context(), stale)
	// Assert the stop kept only the current generation's events and settled without an answer.
	outcome, err := stop.wait(t.Context())
	require.NoError(t, err)
	require.Equal(t, state.Stopped, outcome)
	require.Equal(t, state.Suspended, a.view.Status)
	require.True(t, a.view.Response.IsNone())
	require.ErrorIs(t, <-stale.Ack, ErrStaleHandle)
}

// TestStopHandoffKeepsNaturalSettlement verifies a queued stream event remains eligible before interrupt takes over.
func TestStopHandoffKeepsNaturalSettlement(t *testing.T) {
	t.Parallel()
	// Arrange stop after the current backend emitted a result but before the actor received it.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Running,
		Revision:    5,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	a.accepted, a.stopCanceled = true, true
	retiring := a.epoch
	stop := newCommand(stopCommand, "")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.View.Response.OrEmpty() == "natural answer"
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.SessionSuspended && u.View.Outcome.OrEmpty() == state.Completed
		})),
	)
	// Act on both the pending natural result and a late submission barrier during the handoff.
	a.dispatch(t.Context(), nil, stop)
	a.applyEvent(
		t.Context(),
		NewSettlementEvent(retiring, Settlement{
			Response:     "natural answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}),
	)
	late := NewBarrierEvent(InputSent, retiring)
	a.applyEvent(t.Context(), late)
	a.finishRelease(t.Context(), workerResult{
		epoch:    retiring,
		handle:   nil,
		released: true,
		drained:  nil,
		err:      nil,
		closeErr: nil,
	})
	// Assert the same retiring generation can finish, but cannot start any more input.
	outcome, err := stop.wait(t.Context())
	require.NoError(t, err)
	require.Equal(t, state.Completed, outcome)
	require.Equal(t, "natural answer", a.view.Response.OrEmpty())
	require.ErrorIs(t, <-late.Ack, ErrStaleHandle)
}

// TestNaturalSettlementDoesNotCoverCleanupFault checks that close failures remain independent of a terminal.
func TestNaturalSettlementDoesNotCoverCleanupFault(t *testing.T) {
	t.Parallel()
	// Arrange a retiring handle whose terminal covers its interrupt refusal, but whose close fails.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Running,
		Revision:    5,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	a.accepted, a.stopCanceled = true, true
	stop := newCommand(stopCommand, "")
	a.dispatch(t.Context(), nil, stop)
	refusal, closeErr := errors.New("covered interrupt refusal"), errors.New("independent process cleanup failure")
	terminal := NewSettlementEvent(
		a.saved.Request.Epoch,
		Settlement{
			Response:     "natural answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		},
	)
	terminal.Cause = refusal
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.Detail.Error() == refusal.Error() &&
				u.View.Outcome.OrEmpty() == state.Completed
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.SessionSuspended && u.Detail.Error() == "stop: "+closeErr.Error() &&
				u.View.Status == state.Error
		})),
	)

	// Act on the drain and separate cleanup error.
	a.finishRelease(t.Context(), workerResult{
		epoch:    a.saved.Request.Epoch,
		handle:   nil,
		released: true,
		drained:  []DriverEvent{terminal},
		err:      nil,
		closeErr: closeErr,
	})

	// Assert the cleanup error and the actual turn result remain separate.
	outcome, err := stop.wait(t.Context())
	require.ErrorIs(t, err, closeErr)
	require.NotErrorIs(t, err, refusal)
	require.Equal(t, state.Completed, outcome)
	require.Equal(t, "natural answer", a.view.Response.OrEmpty())
}

// TestStopHandoffKeepsReaderAndCleanupCauses verifies the live and worker routes preserve distinct failures.
func TestStopHandoffKeepsReaderAndCleanupCauses(t *testing.T) {
	t.Parallel()
	// Arrange stop after the fence but before the worker owns the reader drain.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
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
	a.stopCanceled = true
	retiring := a.epoch
	stop := newCommand(stopCommand, "")
	readerErr := errors.New("original RPC framing error")
	interruptErr := errors.New("independent interrupt write failure")
	closeErr := errors.New("independent process close failure")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.View.Revision == 6 && u.View.Outcome.OrEmpty() == state.Failed &&
				u.View.Failure.OrEmpty().Code == codeTurn && u.View.Failure.OrEmpty().Error() == readerErr.Error() &&
				!u.View.Failure.OrEmpty().Uncertain
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.SessionSuspended && u.View.Revision == 7 &&
				u.Detail.Error() == "stop: independent interrupt write failure\nindependent process close failure"
		})),
	)
	// Act on the live loss, then the release result that repeats it and adds separate failures.
	a.dispatch(t.Context(), nil, stop)
	loss := NewObservationLostEvent(retiring, readerErr)
	a.applyEvent(t.Context(), loss)
	a.finishRelease(t.Context(), workerResult{
		epoch:    retiring,
		handle:   nil,
		released: true,
		drained:  []DriverEvent{loss},
		err:      interruptErr,
		closeErr: errors.Join(interruptErr, closeErr),
	})
	// Assert the recorded turn keeps its own cause and stop exposes each original cause once.
	outcome, err := stop.wait(t.Context())
	require.Equal(t, state.Failed, outcome)
	require.EqualError(
		t,
		err,
		"original RPC framing error\nindependent interrupt write failure\nindependent process close failure",
	)
	require.ErrorIs(t, err, readerErr)
	require.ErrorIs(t, err, interruptErr)
	require.ErrorIs(t, err, closeErr)
}

// TestReplacementRejectsObsoleteTurn verifies that an old handle cannot finish a newly accepted turn.
func TestReplacementRejectsObsoleteTurn(t *testing.T) {
	t.Parallel()
	// Arrange a cold conversation whose previous answer was already committed.
	a, repo, reply := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Suspended,
		Revision:    8,
		LastSeq:     8,
		HasRuntime:  false,
		Outcome:     mo.Some(state.Completed),
		Response:    mo.Some("first"),
		Failure:     mo.None[state.FailureError](),
	})
	oldEpoch := a.epoch
	a.epoch = a.manager.epochs.Add(1)
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnAccepted && u.PromptNumber == 2 && u.View.Outcome.IsNone()
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.PromptNumber == 2 && u.View.Response.OrEmpty() == "second"
		})),
	)
	// Act on the next handle's acknowledgment while the previous handle has late records.
	accepted := NewBarrierEvent(TurnAccepted, a.epoch)
	a.applyEvent(t.Context(), accepted)
	late := NewBarrierEvent(TurnAccepted, oldEpoch)
	a.applyEvent(t.Context(), late)
	a.applyEvent(t.Context(), NewSettlementEvent(oldEpoch, Settlement{
		Response:     "stale",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}))
	a.applyEvent(t.Context(), NewSettlementEvent(a.epoch, Settlement{
		Response:     "second",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}))
	// Assert only the new handle can acknowledge and settle the new prompt.
	require.NoError(t, <-accepted.Ack)
	require.NoError(t, (<-reply).err)
	require.ErrorIs(t, <-late.Ack, ErrStaleHandle)
	require.Equal(t, "second", a.view.Response.OrEmpty())
}

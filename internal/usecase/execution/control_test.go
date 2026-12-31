//go:build !integration

package execution

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestCanceledAdmittedCommand distinguishes an unknown outcome from a rejected command.
func TestCanceledAdmittedCommand(t *testing.T) {
	t.Parallel()
	for kind, reason := range map[commandKind]delegation.RejectionReason{
		startCommand: delegation.StartOutcomeUnknown,
		sendCommand:  delegation.SendDeliveryUnknown,
		stopCommand:  delegation.StopOutcomeUnknown,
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
	err := service.Send(t.Context(), mcp.SessionCall{
		Owner: "orch-1",
		ID:    mo.None[string](),
	}, "sf-1", " \t")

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
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Suspended,
		Version: execution.Version{
			Revision:  8,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      8,
		HasRuntime:   false,
		Outcome:      mo.Some(execution.Completed),
		Response:     mo.Some("first"),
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
		Description: "test",
	}
	// Arrange an older read that races with the last actor's commit and eviction.
	stale := view
	stale.Version.Revision--
	stale.LastSeq--
	stale.Outcome = mo.Some(execution.Failed)
	stale.Response = mo.None[string]()
	a := newActor(service, view)
	service.resident[view.ID] = a
	gomock.InOrder(
		queries.EXPECT().ReadSessions(gomock.Any(), "orch-1", "sf-1").DoAndReturn(
			func(context.Context, string, string) ([]delegation.View, error) {
				require.True(t, a.evict(false))
				return []delegation.View{stale}, nil
			}),
		queries.EXPECT().ReadSessions(gomock.Any(), "orch-1", "sf-1").Return([]delegation.View{view}, nil),
	)
	// Act on an already released conversation.
	outcome, err := service.Stop(t.Context(), "orch-1", "sf-1")
	// Assert the committed result is still authoritative for stop.
	require.NoError(t, err)
	require.Equal(t, execution.Completed, outcome)
}

// TestResidentStopConsumesOnlyObservedFailure checks parent, operator, and storage-fault requests on a released actor.
func TestResidentStopConsumesOnlyObservedFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		requester string
		fault     bool
	}{
		{name: "parent", requester: branch.Parent, fault: false},
		{name: "operator", requester: branch.User, fault: false},
		{name: "storage fault", requester: branch.Parent, fault: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a resident released actor with an unread failure owned by the earlier prompt.
			view := coldView()
			view.Status = execution.Error
			view.Version.AttemptID = 2
			view.Attempt = execution.Refused
			view.Outcome = mo.Some(execution.Failed)
			view.ResultAttempt = mo.Some[int64](1)
			storageErr := errors.New("test storage fault")
			if tc.fault {
				view.Failure = mo.Some(execution.Acknowledged.Failure(codeStorage, storageErr))
			}
			a, repo, _ := newFaultActor(t, view)
			stop := newCommand(stopCommand, "")
			stop.stoppedBy = tc.requester
			if tc.requester == branch.Parent && !tc.fault {
				repo.EXPECT().ConsumeDelivery(gomock.Any(), view.ID, int64(1), gomock.Any()).Return(nil)
			}

			// Act by observing the already-settled failure through stop.
			a.dispatch(t.Context(), nil, stop)
			outcome, err := stop.wait(t.Context())

			// Assert the stop returns the confirmed outcome or propagates the storage fault without consuming it.
			require.Equal(t, execution.Failed, outcome)
			if tc.fault {
				require.ErrorIs(t, err, storageErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestStopDrainRejectsObsoleteSettlement verifies that draining one handle cannot apply another handle's result.
func TestStopDrainRejectsObsoleteSettlement(t *testing.T) {
	t.Parallel()
	// Arrange an accepted turn and a drain containing an obsolete settlement before valid progress.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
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
		Description: "test",
	})
	oldEpoch := a.epoch
	a.epoch = a.manager.epochs.Add(1)
	a.saved.Request.BackendID = "native"
	a.saved.Request.Epoch = a.epoch
	a.fenceHandle()
	stop := newCommand(stopCommand, "")
	a.release = &releaseRequest{
		consumeOnCommit: false,
		consumed:        false,
		lateHandle:      nil,
		reason:          releaseStop,
		reply:           stop.reply,
		loss:            nil,
		writeFault:      nil,
		handoff:         nil,
	}
	progress := execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.Text,
		Text:        "partial output",
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	}
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.Output && reflect.DeepEqual(u.Progress, progress) &&
				u.View.Version.Revision == 6
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.View.Outcome.OrEmpty() == execution.Stopped &&
				u.View.Version.Revision == 7
		})),
	)
	// Act on the drain and on a delayed commit barrier from the released handle.
	a.finishRelease(t.Context(), workerResult{
		attemptID: a.view.Version.AttemptID,
		epoch:     a.saved.Request.Epoch,
		handle:    nil,
		released:  true,
		err:       nil,
		closeErr:  nil,
		drained: []DriverEvent{
			NewSettlementEvent(oldEpoch, execution.Settlement{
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
	require.Equal(t, execution.Stopped, outcome)
	require.Equal(t, execution.Suspended, a.view.Status)
	require.True(t, a.view.Response.IsNone())
	require.ErrorIs(t, <-stale.Ack, ErrStaleHandle)
}

// TestStopHandoffKeepsNaturalSettlement verifies a queued stream event remains eligible before interrupt takes over.
func TestStopHandoffKeepsNaturalSettlement(t *testing.T) {
	t.Parallel()
	// Arrange stop after the current backend emitted a result but before the actor received it.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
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
		Description: "test",
	})
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	retiring := a.epoch
	stop := newCommand(stopCommand, "")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.InterruptIntent && u.EventPromptNumber == 1
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.View.Response.OrEmpty() == "natural answer"
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.SessionSuspended && u.View.Outcome.OrEmpty() == execution.Completed
		})),
	)
	// Act and assert: only the explicit Stop can authorize a dependent interrupt during the handoff.
	premature := NewBarrierEvent(StopInterruptIntent, retiring)
	a.applyEvent(t.Context(), premature)
	require.ErrorIs(t, <-premature.Ack, ErrStaleHandle)
	a.dispatch(t.Context(), nil, stop)
	intent := NewBarrierEvent(StopInterruptIntent, retiring)
	a.applyEvent(t.Context(), intent)
	require.NoError(t, <-intent.Ack)
	for _, kind := range []DriverEventKind{RetryInput, TurnEffect, InterruptIntent} {
		lateEffect := NewBarrierEvent(kind, retiring).ForAttempt(turnState.Version.AttemptID)
		a.applyEvent(t.Context(), lateEffect)
		require.ErrorIs(t, <-lateEffect.Ack, ErrStaleHandle)
	}
	// Act on the pending natural result and a late submission barrier.
	a.applyEvent(
		t.Context(),
		NewSettlementEvent(retiring, execution.Settlement{
			Response:     "natural answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}),
	)
	late := NewBarrierEvent(InputSent, retiring)
	a.applyEvent(t.Context(), late)
	a.finishRelease(t.Context(), workerResult{
		attemptID: a.view.Version.AttemptID,
		epoch:     retiring,
		handle:    nil,
		released:  true,
		drained:   nil,
		err:       nil,
		closeErr:  nil,
	})
	// Assert the same retiring generation can finish, but cannot start any more input.
	outcome, err := stop.wait(t.Context())
	require.NoError(t, err)
	require.Equal(t, execution.Completed, outcome)
	require.Equal(t, "natural answer", a.view.Response.OrEmpty())
	require.ErrorIs(t, <-late.Ack, ErrStaleHandle)
}

// TestNaturalSettlementDoesNotCoverCleanupFault checks that close failures remain independent of a terminal.
func TestNaturalSettlementDoesNotCoverCleanupFault(t *testing.T) {
	t.Parallel()
	// Arrange a retiring handle whose terminal covers its interrupt refusal, but whose close fails.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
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
		Description: "test",
	})
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	stop := newCommand(stopCommand, "")
	a.dispatch(t.Context(), nil, stop)
	refusal, closeErr := errors.New("covered interrupt refusal"), errors.New("independent process cleanup failure")
	terminal := NewSettlementEvent(
		a.saved.Request.Epoch,
		execution.Settlement{
			Response:     "natural answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		},
	)
	terminal.Cause = refusal
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.Detail.Error() == refusal.Error() &&
				u.View.Outcome.OrEmpty() == execution.Completed
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.SessionSuspended && u.Detail.Error() == "stop: "+closeErr.Error() &&
				u.View.Status == execution.Error
		})),
	)

	// Act on the drain and separate cleanup error.
	a.finishRelease(t.Context(), workerResult{
		attemptID: a.view.Version.AttemptID,
		epoch:     a.saved.Request.Epoch,
		handle:    nil,
		released:  true,
		drained:   []DriverEvent{terminal},
		err:       nil,
		closeErr:  closeErr,
	})

	// Assert the cleanup error and the actual turn result remain separate.
	outcome, err := stop.wait(t.Context())
	require.ErrorIs(t, err, closeErr)
	require.NotErrorIs(t, err, refusal)
	require.Equal(t, execution.Completed, outcome)
	require.Equal(t, "natural answer", a.view.Response.OrEmpty())
}

// TestStopHandoffKeepsReaderAndCleanupCauses verifies the live and worker routes preserve distinct failures.
func TestStopHandoffKeepsReaderAndCleanupCauses(t *testing.T) {
	t.Parallel()
	// Arrange stop after the fence but before the worker owns the reader drain.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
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
		Description: "test",
	})
	a.startReply = nil
	a.saved.Request.Epoch, a.saved.Request.BackendID = a.epoch, "native"
	retiring := a.epoch
	stop := newCommand(stopCommand, "")
	readerErr := errors.New("original RPC framing error")
	interruptErr := errors.New("independent interrupt write failure")
	closeErr := errors.New("independent process close failure")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.View.Version.Revision == 6 &&
				u.View.Outcome.OrEmpty() == execution.Failed &&
				u.View.Failure.OrEmpty().Code == execution.CodeTurn &&
				u.View.Failure.OrEmpty().Error() == readerErr.Error() &&
				!u.View.Failure.OrEmpty().Uncertain
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.SessionSuspended && u.View.Version.Revision == 7 &&
				u.Detail.Error() == "stop: independent interrupt write failure\nindependent process close failure"
		})),
	)
	// Act on the live loss, then the release result that repeats it and adds separate failures.
	a.dispatch(t.Context(), nil, stop)
	loss := NewObservationLostEvent(retiring, readerErr)
	a.applyEvent(t.Context(), loss)
	a.finishRelease(t.Context(), workerResult{
		attemptID: a.view.Version.AttemptID,
		epoch:     retiring,
		handle:    nil,
		released:  true,
		drained:   []DriverEvent{loss},
		err:       interruptErr,
		closeErr:  errors.Join(interruptErr, closeErr),
	})
	// Assert the recorded turn keeps its own cause and stop exposes each original cause once.
	outcome, err := stop.wait(t.Context())
	require.Equal(t, execution.Failed, outcome)
	require.EqualError(
		t,
		err,
		"original RPC framing error\nindependent interrupt write failure\nindependent process close failure",
	)
	require.ErrorIs(t, err, readerErr)
	require.ErrorIs(t, err, interruptErr)
	require.ErrorIs(t, err, closeErr)
}

// TestStopKeepsSubmissionExit preserves an independent process exit during the cancellation handoff.
func TestStopKeepsSubmissionExit(t *testing.T) {
	t.Parallel()
	// Arrange an active turn and a follow-up that crossed its input barrier.
	state := execution.Reserve("sf-7").BeginTurn().Admit()
	state.Attempt = execution.Dispatching
	a, repo, reply := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       state,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "exit",
	})
	a.saved.Request.Epoch = a.epoch
	a.busy = true
	exit := SubmissionExitError{
		Cause:      errors.New("independent process exit"),
		PaneScreen: "diagnostic",
	}
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.SubmissionFailed && u.PaneScreen == exit.PaneScreen &&
				u.SubmissionFailure.OrEmpty().Uncertain
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.View.Outcome.OrEmpty() == execution.Failed &&
				errors.Is(u.View.Failure.OrEmpty(), exit.Cause)
		})),
	)

	// Act when the worker reports an exit after Stop fenced the handle.
	a.dispatch(t.Context(), nil, newCommand(stopCommand, ""))
	a.finishSubmit(t.Context(), workerResult{
		epoch:     a.saved.Request.Epoch,
		attemptID: a.view.Version.AttemptID,
		handle:    nil,
		released:  false,
		drained:   nil,
		err:       exit,
		closeErr:  nil,
	})

	// Assert the follow-up retains the observed exit rather than a synthetic cancellation.
	require.Len(t, reply, 1)
	require.ErrorIs(t, (<-reply).err, exit.Cause)
}

// TestReplacementRejectsObsoleteTurn verifies that an old handle cannot finish a newly accepted turn.
func TestReplacementRejectsObsoleteTurn(t *testing.T) {
	t.Parallel()
	// Arrange a cold conversation whose previous answer was already committed.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Suspended,
		Version: execution.Version{
			Revision:  8,
			AttemptID: 2,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      8,
		HasRuntime:   false,
		Outcome:      mo.Some(execution.Completed),
		Response:     mo.Some("first"),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, repo, reply := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
	})
	oldEpoch := a.epoch
	a.epoch = a.manager.epochs.Add(1)
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnAccepted && u.PromptNumber == 2 && u.View.Outcome.IsNone()
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.PromptNumber == 2 && u.View.Response.OrEmpty() == "second"
		})),
	)
	// Act on the next handle's acknowledgment while the previous handle has late records.
	accepted := NewBarrierEvent(TurnAccepted, a.epoch).ForAttempt(turnState.Version.AttemptID)
	a.applyEvent(t.Context(), accepted)
	late := NewBarrierEvent(TurnAccepted, oldEpoch)
	a.applyEvent(t.Context(), late)
	a.applyEvent(t.Context(), NewSettlementEvent(oldEpoch, execution.Settlement{
		Response:     "stale",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}))
	a.applyEvent(t.Context(), NewSettlementEvent(a.epoch, execution.Settlement{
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

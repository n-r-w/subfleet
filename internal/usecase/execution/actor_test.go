//go:build !integration

package execution

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestRejectedAdmission pins the storage fault before any worker preparation can run.
func TestRejectedAdmission(t *testing.T) {
	t.Parallel()
	// Arrange a failed admission on a conversation that still has its original answer.
	state := execution.Reserve("sf-7").BeginTurn().Settle(execution.Settlement{
		Response:     "prior",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	})
	a, repo, _ := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       state,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "follow-up",
	})
	rejected := errors.New("injected attempt write failure")
	repo.EXPECT().AdmitAttempt(gomock.Any(), state.Admit(), int64(2), mo.None[string]()).Return(rejected)
	fault := expectFault(t, a)
	jobs := make(chan func() workerResult, 1)
	command := newCommand(sendCommand, "candidate")

	// Act on the follow-up without allowing a worker to run.
	a.submit(t.Context(), jobs, command)

	// Assert the rejected admission neither authorized work nor advanced the live fault's version.
	require.Empty(t, jobs)
	require.Len(t, command.reply, 1)
	require.ErrorIs(t, (<-command.reply).err, rejected)
	observed := <-fault
	require.Equal(t, state.Version, observed.Version)
	require.Equal(t, "prior", observed.WaitResponse().OrEmpty())
	require.False(t, observed.Failure.OrEmpty().Uncertain)
}

// TestPendingShutdown records cancellation separately from an already settled answer.
func TestPendingShutdown(t *testing.T) {
	t.Parallel()
	// Arrange an admitted follow-up whose preparation has not reached dispatch.
	state := execution.Reserve("sf-7").BeginTurn().Settle(execution.Settlement{
		Response:     "answer",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}).Admit()
	a, repo, reply := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       state,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "follow-up",
	})
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
		return u.Event == execution.SubmissionFailed && u.View.Attempt == execution.Canceled &&
			u.EventPromptNumber == 2 && !u.SubmissionFailure.OrEmpty().Uncertain
	}))

	// Act before the worker can write.
	err := a.finishShutdown(t.Context(), execution.Suspended, nil)

	// Assert the caller sees a definite cancellation, and the previous answer remains visible.
	require.NoError(t, err)
	require.Equal(t, "answer", a.view.WaitResponse().OrEmpty())
	require.Len(t, reply, 1)
	require.ErrorIs(t, (<-reply).err, errClosing)
}

// TestLateCompletionAfterNewAdmission checks that handle reuse does not transfer a prior worker's result.
func TestLateCompletionAfterNewAdmission(t *testing.T) {
	t.Parallel()
	// Arrange an old preparation refusal on the same handle as a newer candidate.
	state := execution.Reserve("sf-7").BeginTurn()
	a, repo, _ := newFaultActor(t, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       state,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "follow-up",
	})
	ctrl := gomock.NewController(t)
	flows := NewMockWorkflowSupport(ctrl)
	a.manager.workflows = flows
	a.handle = NewMockAgentHandle(ctrl)
	a.saved.Request.Epoch = a.epoch
	repo.EXPECT().AdmitAttempt(gomock.Any(), state.Admit(), int64(2), mo.None[string]())
	flows.EXPECT().
		Guidance(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return("", errors.New("old failure"))
	jobs := make(chan func() workerResult, 1)
	a.submit(t.Context(), jobs, newCommand(sendCommand, "old"))
	late := (<-jobs)()
	t.Cleanup(a.cancelSubmit)
	current := newCommand(sendCommand, "current")
	a.view.State = a.view.Admit()
	a.startReply = current.reply

	// Act as if the old result and an uncorrelated dispatch arrived after the new admission.
	a.finishSubmit(t.Context(), late)
	unbound := NewBarrierEvent(InputSent, a.epoch)
	a.applyEvent(t.Context(), unbound)

	// Assert handle identity alone cannot authorize dispatch or settle the newer command.
	require.ErrorIs(t, <-unbound.Ack, ErrStaleHandle)
	require.Empty(t, current.reply)
	require.Equal(t, execution.Preparing, a.view.Attempt)
}

// TestRefusalWriteFaultKeepsCertainty verifies that a failed write cannot turn a refusal into possible delivery.
func TestRefusalWriteFaultKeepsCertainty(t *testing.T) {
	t.Parallel()
	// Arrange an attempted submission and a repository that cannot persist its refusal.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Starting,
		Version: execution.Version{
			Revision:  3,
			AttemptID: 1,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      3,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, repo, reply := newFaultActor(
		t,
		delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "test",
		},
	)
	writeErr := errors.New("original write fault!")
	backend := errors.New("backend refused!\nsecond line.")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(int64(0), writeErr)
	published := expectFault(t, a)
	// Act on a definitive rejection from the backend.
	a.failJob(t.Context(), RefusalError{Cause: backend})
	// Assert the live failure preserves both causes and the last committed boundary without uncertainty.
	failure := <-published
	require.Equal(t, int64(3), failure.LastSeq)
	require.Equal(t, execution.Failed, failure.Outcome.OrEmpty())
	require.False(t, failure.Failure.OrEmpty().Uncertain)
	for _, err := range []error{(<-reply).err, failure.Failure.OrEmpty()} {
		require.EqualError(t, err, "original write fault!\nbackend refused!\nsecond line.")
		require.ErrorIs(t, err, writeErr)
		require.ErrorIs(t, err, backend)
	}
}

// TestExitWriteFaultKeepsCommittedOutcome verifies an exit fault does not replace a settled turn.
func TestExitWriteFaultKeepsCommittedOutcome(t *testing.T) {
	t.Parallel()
	// Arrange a settled turn whose next diagnostic cannot be committed.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Idle,
		Version: execution.Version{
			Revision:  7,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      7,
		HasRuntime:   false,
		Outcome:      mo.Some(execution.Completed),
		Response:     mo.Some("settled answer"),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, repo, _ := newFaultActor(
		t,
		delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "test",
		},
	)
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(int64(0), errors.New("original write fault!"))
	published := expectFault(t, a)
	// Act on backend exit and then on a durability event from the detached epoch.
	oldEpoch := a.epoch
	exit := errors.New("original backend exit!")
	err := a.applyCurrent(t.Context(), NewExitEvent(a.epoch, exit))
	stale := NewBarrierEvent(TurnAccepted, oldEpoch)
	a.applyEvent(t.Context(), stale)
	// Assert exit diagnostics accompany, rather than replace, the committed answer.
	require.EqualError(t, err, "original write fault!")
	failure := <-published
	require.Equal(t, int64(7), failure.LastSeq)
	require.Equal(t, execution.Completed, failure.Outcome.OrEmpty())
	require.Equal(t, "settled answer", failure.Response.OrEmpty())
	require.Equal(t, "original write fault!\noriginal backend exit!", failure.Failure.OrEmpty().Error())
	require.ErrorIs(t, failure.Failure.OrEmpty(), exit)
	require.ErrorIs(t, <-stale.Ack, ErrStaleHandle)

	require.False(t, a.evict(false))
}

// TestAcknowledgmentCommitWinsSubmissionDeadline preserves an accepted turn despite a racing waiter timeout.
func TestAcknowledgmentCommitWinsSubmissionDeadline(t *testing.T) {
	t.Parallel()
	// Arrange an actor about to publish acceptance and then a terminal response.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Starting,
		Version: execution.Version{
			Revision:  3,
			AttemptID: 1,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      3,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	a, repo, reply := newFaultActor(
		t,
		delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "test",
		},
	)
	a.withContext = true
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnAccepted && u.Assignment == AssignmentDelivered
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.Assignment == AssignmentClearPending &&
				u.View.Outcome.OrEmpty() == execution.Completed
		})),
	)
	// Act as though the submit worker's timer fires while the commit acknowledgment is in flight.
	epoch := a.epoch
	acceptance := NewBarrierEvent(TurnAccepted, epoch).ForAttempt(turnState.Version.AttemptID)
	a.applyEvent(t.Context(), acceptance)
	require.NoError(t, (<-reply).err)
	a.failJob(t.Context(), context.DeadlineExceeded)
	a.applyEvent(
		t.Context(),
		NewSettlementEvent(epoch, execution.Settlement{
			Response:     "accepted answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}),
	)
	// Assert the accepted generation remains eligible to commit the result.
	require.NoError(t, <-acceptance.Ack)
	require.Equal(t, epoch, a.epoch)
	require.Equal(t, execution.Completed, a.view.Outcome.OrEmpty())
	require.Equal(t, "accepted answer", a.view.Response.OrEmpty())
	require.ErrorIs(t, barrier(t, a, RetryInput, turnState.Version.AttemptID), ErrStaleHandle)
}

// TestOverlapPublishesOnlyCommittedDecision verifies that the complete decision is one publication.
func TestOverlapPublishesOnlyCommittedDecision(t *testing.T) {
	t.Parallel()
	// Arrange an active turn and a guided candidate whose input intent is already committed.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 2,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      5,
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
		Description: "overlap",
	}
	a, repo, reply := newFaultActor(t, view)
	a.prompt = "follow-up"
	a.withContext = true
	wake := make(chan struct{})
	publisher := NewMockLivePublisher(gomock.NewController(t))
	publisher.EXPECT().ExecutionCommitted(view.ID).Do(func(string) { close(wake) })
	publisher.EXPECT().SetAttachHint(view.ID, execution.AttachHint{}).AnyTimes()
	a.manager.live = publisher
	cause := errors.New("could not attribute the two runs")
	repo.EXPECT().CommitTurn(
		gomock.Any(),
		gomock.Cond(func(u TurnUpdate) bool {
			// Check the observable boundary while the repository is still committing the batch.
			require.Equal(t, view, a.view)
			select {
			case <-wake:
				t.Fatal("readers woke before the overlap decision committed")
			default:
			}
			return u.Event == execution.TurnFinished && u.View.Version.Revision == 6 && u.PromptNumber == 1 &&
				u.Assignment == AssignmentClearPending && u.View.Failure.OrEmpty().Error() == cause.Error()
		}),
		gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnAccepted && u.View.Version.Revision == 7 && u.PromptNumber == 2 &&
				u.View.Outcome.IsNone() && u.Prompt == a.prompt && u.Assignment == AssignmentDeferPending
		}),
		gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.View.Version.Revision == 8 && u.PromptNumber == 2 &&
				u.Assignment == AssignmentClearPending && u.View.Status == execution.Suspended &&
				u.View.Failure.OrEmpty().Error() == cause.Error()
		}),
	).Return(int64(11), nil)
	// Act on a conflict without evidence that the candidate started.
	event := NewBarrierEvent(TurnConflict, a.epoch).ForAttempt(turnState.Version.AttemptID)
	event.Cause = cause
	err := a.applyCurrent(t.Context(), event)
	// Assert the caller sees the failure and only the final view is published.
	require.NoError(t, err)
	require.EqualError(t, (<-reply).err, cause.Error())
	require.Equal(t, int64(8), a.view.Version.Revision)
	require.Equal(t, int64(11), a.view.LastSeq)
	require.Equal(t, execution.Uncertain, a.view.Attempt)
	require.Equal(t, int64(2), a.saved.PromptNumber)
	select {
	case <-wake:
	default:
		t.Fatal("readers did not wake after the overlap decision committed")
	}
}

// TestOverlapWriteFaultPreservesOriginalDiagnostics checks the live cause after an overlap rollback.
func TestOverlapWriteFaultPreservesOriginalDiagnostics(t *testing.T) {
	t.Parallel()
	// Arrange a pending follow-up, an attribution failure and a failing history commit.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 2,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      5,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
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
		Description: "overlap",
	})
	writeErr := errors.New("original write error")
	attributionErr := errors.New("could not attribute the two runs")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(int64(0), writeErr)

	published := expectFault(t, a)
	// Act on a confirmed start whose results cannot be attributed to either turn.
	event := NewBarrierEvent(OverlappingStart, a.epoch).ForAttempt(a.view.Version.AttemptID)
	event.Cause = attributionErr
	err := a.applyCurrent(t.Context(), event)

	// Assert the operator-facing fault and command error keep both causes and their own delivery facts.
	require.ErrorIs(t, err, writeErr)
	view := <-published
	require.Equal(t, int64(5), view.LastSeq)
	for _, check := range []struct {
		err       error
		uncertain bool
	}{{view.Failure.OrEmpty(), false}, {(<-reply).err, true}} {
		var failure execution.FailureError
		require.ErrorAs(t, check.err, &failure)
		require.Equal(t, codeStorage, failure.Code)
		require.Equal(t, check.uncertain, failure.Uncertain)
		require.False(t, failure.MayHaveEffects)
		require.EqualError(t, failure, errors.Join(writeErr, attributionErr).Error())
		require.ErrorIs(t, failure, attributionErr)
		require.ErrorIs(t, failure, writeErr)
	}
}

// TestWriteFaultSeparatesCurrentTurnAndCandidate verifies each reply and view keeps its own delivery facts.
func TestWriteFaultSeparatesCurrentTurnAndCandidate(t *testing.T) {
	t.Parallel()
	// Arrange failures while writing progress or recording the conclusion of the pending candidate.
	cases := []struct {
		name           string
		settled        bool
		candidateErr   error
		uncertain      bool
		mayHaveEffects bool
	}{
		{name: "follow-up acceptance", settled: true, candidateErr: nil, uncertain: true, mayHaveEffects: false},
		{
			name:           "refused follow-up",
			settled:        true,
			candidateErr:   RefusalError{Cause: errors.New("known refusal")},
			uncertain:      false,
			mayHaveEffects: false,
		},
		{name: "active output write", settled: false, candidateErr: nil, uncertain: true, mayHaveEffects: false},
		{
			name:           "uncertain candidate",
			settled:        false,
			candidateErr:   context.Canceled,
			uncertain:      true,
			mayHaveEffects: false,
		},
		{
			name:           "refused candidate",
			settled:        false,
			candidateErr:   RefusalError{Cause: errors.New("known refusal")},
			uncertain:      false,
			mayHaveEffects: false,
		},
		{
			name:           "handled candidate",
			settled:        false,
			candidateErr:   HandledInputError{Cause: errors.New("extension handled input")},
			uncertain:      false,
			mayHaveEffects: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			turnState := execution.State{
				StoppedBy:     mo.None[string](),
				CandidateStop: mo.None[string](),
				ID:            "sf-7",
				Status:        execution.Running,
				Version: execution.Version{
					Revision:  5,
					AttemptID: 2,
				},
				Attempt:      execution.Dispatching,
				LastSeq:      5,
				HasRuntime:   false,
				Outcome:      mo.None[execution.Outcome](),
				Response:     mo.None[string](),
				Failure:      mo.None[execution.FailureError](),
				ContextUsage: mo.None[execution.ContextUsage](),
				SessionUsage: mo.None[execution.SessionUsage](),
			}
			if tc.settled {
				turnState.Status = execution.Idle
				turnState.Outcome = mo.Some(execution.Completed)
				turnState.Response = mo.Some("settled answer")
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
			writeErr := errors.New("original write error")
			repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(int64(0), writeErr)
			published := expectFault(t, a)
			// Act on a failed commit while a different attempted prompt still awaits a reply.
			if tc.settled && tc.candidateErr == nil {
				require.ErrorIs(t, a.acceptTurn(t.Context(), NewBarrierEvent(TurnAccepted, a.epoch)), writeErr)
			} else if tc.candidateErr == nil {
				require.ErrorIs(t, a.recordOutput(t.Context(), NewOutputEvent(a.epoch, execution.Progress{})), writeErr)
			} else {
				require.ErrorIs(
					t,
					a.recordSubmissionFailure(t.Context(), a.submissionFailure(tc.candidateErr), ""),
					writeErr,
				)
			}
			// Assert the diagnostic describes the visible prompt without replacing a settled answer.
			var sendFault execution.FailureError
			require.ErrorAs(t, (<-reply).err, &sendFault)
			require.Equal(t, tc.uncertain, sendFault.Uncertain)
			require.Equal(t, tc.mayHaveEffects, sendFault.MayHaveEffects)
			stored := <-published
			require.Equal(t, int64(5), stored.LastSeq)
			fault := stored.Failure.OrEmpty()
			require.Equal(t, codeStorage, fault.Code)
			if tc.settled {
				require.Equal(t, "settled answer", stored.WaitResponse().OrEmpty())
				require.Equal(t, sendFault.Uncertain, fault.Uncertain)
				require.Equal(t, sendFault.MayHaveEffects, fault.MayHaveEffects)
			} else {
				require.False(t, fault.Uncertain)
				require.False(t, fault.MayHaveEffects)
			}
			require.ErrorContains(t, fault, writeErr.Error())
			require.ErrorIs(t, fault, writeErr)
			require.ErrorIs(t, sendFault, writeErr)
			if tc.candidateErr != nil {
				require.ErrorContains(t, sendFault, tc.candidateErr.Error())
				require.ErrorContains(t, fault, tc.candidateErr.Error())
				require.ErrorIs(t, sendFault, tc.candidateErr)
				require.ErrorIs(t, fault, tc.candidateErr)
			}
		})
	}
}

// TestLossSeparatesActiveTurnAndPendingCandidate verifies the two delivery scopes when no stop has canceled the send.
func TestLossSeparatesActiveTurnAndPendingCandidate(t *testing.T) {
	t.Parallel()
	// Arrange a still-running accepted turn and an attempted but unanswered follow-up.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  5,
			AttemptID: 2,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      5,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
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
		Description: "loss",
	})
	cause := errors.New("original native exit")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.SubmissionFailed && u.EventPromptNumber == 2 && u.PromptNumber == 1 &&
				u.SubmissionFailure.OrEmpty().Uncertain && u.SubmissionFailure.OrEmpty().Error() == cause.Error()
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.TurnFinished && u.EventPromptNumber == 1 && u.PromptNumber == 1 &&
				!u.View.Failure.OrEmpty().Uncertain && u.View.Failure.OrEmpty().Error() == cause.Error()
		})),
	)
	// Act on a process exit reaching the actor before a submission result or abort.
	a.applyEvent(t.Context(), NewExitEvent(a.epoch, cause))
	// Assert the candidate receives the uncertainty; the original failure retains its actual cause.
	var sendFault execution.FailureError
	require.ErrorAs(t, (<-reply).err, &sendFault)
	require.True(t, sendFault.Uncertain)
	require.False(t, a.view.Failure.OrEmpty().Uncertain)
}

// TestNonResumableSettlementTransitionsToErrorAndDetaches verifies poisoned settlement detaches and blocks send.
func TestNonResumableSettlementTransitionsToErrorAndDetaches(t *testing.T) {
	t.Parallel()
	// Arrange a running actor with a live handle and attach hint.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-12",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  4,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      4,
		HasRuntime:   true,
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
		Description: "poisoned",
	})
	ctrl := gomock.NewController(t)
	a.handle = NewMockAgentHandle(ctrl)
	a.adapter = NewMockDriver(ctrl)
	publisher := NewMockLivePublisher(ctrl)
	publisher.EXPECT().ExecutionCommitted(a.view.ID)
	publisher.EXPECT().SetAttachHint(a.view.ID, execution.AttachHint{})
	a.manager.live = publisher
	oldEpoch := a.epoch
	cause := errors.New("conversation state corrupted\nThis session cannot be resumed.")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
		failure := u.View.Failure.OrEmpty()
		return u.Event == execution.TurnFinished &&
			u.View.Status == execution.Error &&
			u.View.Outcome.OrEmpty() == execution.Failed &&
			failure.Code == execution.CodeCorrupted &&
			failure.Error() == cause.Error()
	}))

	// Act by applying a non-resumable TurnSettled failure event.
	a.applyEvent(t.Context(), NewSettlementEvent(oldEpoch, execution.Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      false,
		NonResumable: true,
	}))

	// Assert status is error, handle is detached for release, attach hint is cleared, and follow-up send is rejected.
	require.Equal(t, execution.Error, a.view.Status)
	require.Equal(t, execution.CodeCorrupted, a.view.Failure.OrEmpty().Code)
	require.NotEqual(t, oldEpoch, a.epoch)
	require.NotNil(t, a.release)
	require.Equal(t, releaseFailure, a.release.reason)
	sendErr := a.canSubmit(sendCommand)
	require.ErrorIs(t, sendErr, cause)
	require.Equal(
		t,
		delegation.SessionNotResumable.WithCause(
			fmt.Errorf("session %q cannot be resumed: %w", "sf-1", a.view.Failure.OrEmpty()),
		),
		sendErr,
	)
}

// TestSettledTurnFailureLogsStructuredCause verifies settled failures emit the required daemon warning log fields.
//
//nolint:paralleltest // Replaces the process-wide slog default logger for the duration of the test.
func TestSettledTurnFailureLogsStructuredCause(t *testing.T) {
	// Arrange a JSON slog default logger to verify the required daemon warning log fields.
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-15",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  4,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      4,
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
		Description: "verify",
	})
	a.saved.Backend = "antigravity-acp"
	a.startedAt = time.Now().Add(-2 * time.Second)
	cause := errors.New("backend verification required\nVerification URL: https://example.com/verify")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any())

	// Act by settling a resumable failed turn.
	a.applyEvent(t.Context(), NewSettlementEvent(a.epoch, execution.Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      false,
		NonResumable: false,
	}))

	// Assert status remains idle with turn_failed and daemon warning log includes operator context.
	require.Equal(t, execution.Idle, a.view.Status)
	require.Nil(t, a.release)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "WARN", entry["level"])
	require.Equal(t, "sf-15", entry["session_id"])
	require.Equal(t, "worker", entry["agent"])
	require.Equal(t, "antigravity-acp", entry["backend"])
	require.InDelta(t, float64(1), entry["turn"], 0)
	require.Equal(t, execution.CodeTurn, entry["code"])
	require.Equal(t, string(execution.Idle), entry["status"])
	require.NotEmpty(t, entry["duration"])
	require.Equal(t, cause.Error(), entry["error"])
}

// TestActorLifecycleLogsStructuredContext verifies start, accept, settle, failure and release emit operator context.
//
//nolint:paralleltest // Replaces the process-wide slog default logger for the duration of the test.
func TestActorLifecycleLogsStructuredContext(t *testing.T) {
	// Arrange a JSON slog default logger and an actor with complete launch metadata.
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-90",
		Status:        execution.Starting,
		Version: execution.Version{
			Revision:  1,
			AttemptID: 1,
		},
		Attempt:      execution.Preparing,
		LastSeq:      1,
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
		Agent:       "reviewer",
		Description: "check auth diff",
	})
	a.saved = SavedLaunch{
		Accepted: false,
		Request: LaunchRequest{
			ID:           "sf-90",
			PhysicalCWD:  "/work/repo",
			Agent:        "reviewer",
			Depth:        1,
			Epoch:        0,
			AttemptID:    0,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Prepared: PreparedLaunch{
			Driver:           driver.ACP,
			HandlerID:        "antigravity-acp",
			InstalledVersion: "1.5.25",
			Snapshot:         nil,
			ManagedAgent:     "",
		},
		Backend:        "antigravity-acp",
		Initiator:      "pi",
		GitCommonDir:   mo.None[string](),
		Model:          "gemini-2.5-pro",
		Thinking:       "high",
		IdleTTLSeconds: 300,
		PromptNumber:   1,
		CleanupBlocked: false,
	}
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Times(3)

	// Act through reservation, turn acceptance, settlement, failure reporting and release.
	jobs := make(chan func() workerResult, 1)
	a.submit(t.Context(), jobs, newCommand(startCommand, "hello"))
	<-jobs
	require.NoError(t, a.acceptTurn(t.Context(), DriverEvent{
		BackgroundProgress: chat.BackgroundProgress{},
		StartupStatus:      "",
		ContextUsage:       mo.None[execution.ContextUsage](),
		SessionUsage:       mo.None[execution.SessionUsage](),

		Capabilities:        chat.Capabilities{},
		InterruptedAnswerID: mo.None[string](),
		ItemID:              "",
		Delta:               false,
		Kind:                TurnAccepted,
		HandleEpoch:         a.epoch,
		AttemptID:           a.view.Version.AttemptID,
		BackendID:           mo.Some("backend-42"),
		Progress:            mo.None[execution.Progress](),
		ProgressBatch:       nil,
		PriorTurns:          0,
		Result:              mo.None[execution.Settlement](),
		Binding:             PreparedLaunch{},
		DriverState:         DriverState{},
		Cause:               nil,
		PaneScreen:          "",
		Ack:                 nil,
	}))
	a.startedAt = time.Now().Add(-1500 * time.Millisecond)
	require.NoError(t, a.settle(t.Context(), NewSettlementEvent(a.epoch, execution.Settlement{
		Response:     "done",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	})))
	a.reportFailure(t.Context(), execution.FailureError{
		Code:           codeExit,
		Cause:          errors.New("backend exited with status 1"),
		Uncertain:      true,
		MayHaveEffects: false,
	})
	a.release = &releaseRequest{
		consumeOnCommit: false,
		consumed:        false,
		lateHandle:      nil,
		reason:          releaseIdle,
		reply:           nil,
		loss:            nil,
		writeFault:      nil,
		handoff:         nil,
	}
	a.finishRelease(t.Context(), workerResult{
		attemptID: a.view.Version.AttemptID,
		epoch:     a.epoch,
		handle:    nil,
		released:  true,
		drained:   nil,
		err:       nil,
		closeErr:  nil,
	})

	// Assert each log line contains the expected structured operator fields.
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 5)
	parse := func(line string) map[string]any {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		return entry
	}

	reserved := parse(lines[0])
	require.Equal(t, sessionReserved, reserved["msg"])
	require.Equal(t, "sf-90", reserved["session_id"])
	require.Equal(t, "reviewer", reserved["agent"])
	require.Equal(t, "antigravity-acp", reserved["backend"])
	require.Equal(t, string(driver.ACP), reserved["driver"])
	require.Equal(t, "antigravity-acp", reserved["handler"])
	require.Equal(t, "1.5.25", reserved["version"])
	require.Equal(t, "gemini-2.5-pro", reserved["model"])
	require.Equal(t, "high", reserved["thinking"])
	require.Equal(t, "pi", reserved["initiator"])
	require.InDelta(t, float64(1), reserved["depth"], 0)
	require.Equal(t, "/work/repo", reserved["cwd"])
	require.Equal(t, "check auth diff", reserved["description"])

	accepted := parse(lines[1])
	require.Equal(t, sessionAccepted, accepted["msg"])
	require.Equal(t, "reviewer", accepted["agent"])
	require.Equal(t, "antigravity-acp", accepted["backend"])
	require.InDelta(t, float64(1), accepted["turn"], 0)
	require.Equal(t, "start", accepted["kind"])
	require.Equal(t, "backend-42", accepted["backend_session_id"])

	settled := parse(lines[2])
	require.Equal(t, sessionSettled, settled["msg"])
	require.Equal(t, "reviewer", settled["agent"])
	require.Equal(t, "antigravity-acp", settled["backend"])
	require.InDelta(t, float64(1), settled["turn"], 0)
	require.Equal(t, string(execution.Completed), settled["outcome"])
	require.Equal(t, string(execution.Idle), settled["status"])
	require.NotEmpty(t, settled["duration"])

	failed := parse(lines[3])
	require.Equal(t, sessionFailed, failed["msg"])
	require.Equal(t, "reviewer", failed["agent"])
	require.Equal(t, "antigravity-acp", failed["backend"])
	require.Equal(t, codeExit, failed["code"])
	require.Equal(t, true, failed["uncertain"])
	require.Equal(t, "backend exited with status 1", failed["error"])

	released := parse(lines[4])
	require.Equal(t, "session released", released["msg"])
	require.Equal(t, "reviewer", released["agent"])
	require.Equal(t, "antigravity-acp", released["backend"])
	require.Equal(t, string(releaseIdle), released["reason"])
	require.Equal(t, string(execution.Suspended), released["status"])
}

// newFaultActor prepares a single-turn actor without a process, transport or real storage.
func newFaultActor(t *testing.T, view delegation.View) (*actor, *MockSessionRepository, <-chan commandResult) {
	t.Helper()
	repo := NewMockSessionRepository(gomock.NewController(t))
	_, cancelHandle := context.WithCancel(t.Context())
	_, cancelSubmit := context.WithCancel(t.Context())
	t.Cleanup(cancelHandle)
	t.Cleanup(cancelSubmit)
	reply := make(chan commandResult, 1)
	a := newActor(New(repo, nil, nil, nil, nil, newPublisher(t), nil), view)
	a.epoch = a.manager.epochs.Add(1)
	a.saved.PromptNumber = 1
	a.startReply = reply
	a.cancelHandle, a.cancelSubmit = cancelHandle, cancelSubmit
	return a, repo, reply
}

// newPublisher accepts routine execution notifications and detachments.
func newPublisher(t *testing.T) *MockLivePublisher {
	t.Helper()
	publisher := NewMockLivePublisher(gomock.NewController(t))
	publisher.EXPECT().ExecutionCommitted(gomock.Any()).AnyTimes()
	publisher.EXPECT().SetAttachHint(gomock.Any(), execution.AttachHint{}).AnyTimes()
	return publisher
}

// expectFault captures the observation published after a rejected write.
func expectFault(t *testing.T, a *actor) <-chan delegation.View {
	t.Helper()
	published := make(chan delegation.View, 1)
	publisher := NewMockLivePublisher(gomock.NewController(t))
	publisher.EXPECT().PublishFault(gomock.Any()).Do(func(view delegation.View) { published <- view })
	publisher.EXPECT().SetAttachHint(a.view.ID, execution.AttachHint{}).AnyTimes()
	a.manager.live = publisher
	return published
}

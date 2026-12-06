//go:build !integration

package session

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestRefusalWriteFaultKeepsCertainty verifies that a failed write cannot turn a refusal into possible delivery.
func TestRefusalWriteFaultKeepsCertainty(t *testing.T) {
	t.Parallel()
	// Arrange an attempted submission and a repository that cannot persist its refusal.
	a, repo, reply := newFaultActor(
		t,
		state.View{
			ID:          "sf-7",
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "test",
			Status:      state.Starting,
			LastSeq:     3,
			HasRuntime:  false,
			Outcome:     mo.None[state.Outcome](),
			Response:    mo.None[string](),
			Failure:     mo.None[state.FailureError](),
		},
	)
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(errors.New("original write fault!"))
	// Act on a definitive rejection from the backend.
	a.failJob(t.Context(), RefusalError{Cause: errors.New("backend refused!\nsecond line.")})
	// Assert the live failure preserves both causes and the last committed boundary without uncertainty.
	failure := a.manager.faults["sf-7"]
	require.Equal(t, int64(3), failure.LastSeq)
	require.Equal(t, state.Failed, failure.Outcome.OrEmpty())
	require.False(t, failure.Failure.OrEmpty().Uncertain)
	require.EqualError(t, (<-reply).err, "original write fault!\nbackend refused!\nsecond line.")
}

// TestExitWriteFaultKeepsCommittedOutcome verifies an exit fault does not replace a settled turn.
func TestExitWriteFaultKeepsCommittedOutcome(t *testing.T) {
	t.Parallel()
	// Arrange a settled turn whose next diagnostic cannot be committed.
	a, repo, _ := newFaultActor(
		t,
		state.View{
			ID:          "sf-7",
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "test",
			Status:      state.Idle,
			LastSeq:     7,
			HasRuntime:  false,
			Outcome:     mo.Some(state.Completed),
			Response:    mo.Some("settled answer"),
			Failure:     mo.None[state.FailureError](),
		},
	)
	a.accepted = true
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(errors.New("original write fault!"))
	// Act on backend exit and then on a durability event from the detached epoch.
	oldEpoch := a.epoch
	err := a.applyCurrent(t.Context(), NewExitEvent(a.epoch, errors.New("original backend exit!")))
	stale := NewBarrierEvent(TurnAccepted, oldEpoch)
	a.applyEvent(t.Context(), stale)
	// Assert exit diagnostics accompany, rather than replace, the committed answer.
	require.EqualError(t, err, "original write fault!")
	failure := a.manager.faults["sf-7"]
	require.Equal(t, int64(7), failure.LastSeq)
	require.Equal(t, state.Completed, failure.Outcome.OrEmpty())
	require.Equal(t, "settled answer", failure.Response.OrEmpty())
	require.Equal(t, "original write fault!\noriginal backend exit!", failure.Failure.OrEmpty().Message)
	require.ErrorIs(t, <-stale.Ack, ErrStaleHandle)
}

// TestAcknowledgmentCommitWinsSubmissionDeadline preserves an accepted turn despite a racing waiter timeout.
func TestAcknowledgmentCommitWinsSubmissionDeadline(t *testing.T) {
	t.Parallel()
	// Arrange an actor about to publish acceptance and then a terminal response.
	a, repo, reply := newFaultActor(
		t,
		state.View{
			ID:          "sf-7",
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "test",
			Status:      state.Starting,
			LastSeq:     3,
			HasRuntime:  false,
			Outcome:     mo.None[state.Outcome](),
			Response:    mo.None[string](),
			Failure:     mo.None[state.FailureError](),
		},
	)
	gomock.InOrder(
		repo.EXPECT().
			CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool { return u.Event == state.TurnAccepted })).
			Return(nil),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.View.Outcome.OrEmpty() == state.Completed
		})).Return(nil),
	)
	// Act as though the submit worker's timer fires while the commit acknowledgment is in flight.
	epoch := a.epoch
	acceptance := NewBarrierEvent(TurnAccepted, epoch)
	a.applyEvent(t.Context(), acceptance)
	require.NoError(t, (<-reply).err)
	a.failJob(t.Context(), context.DeadlineExceeded)
	a.applyEvent(
		t.Context(),
		NewSettlementEvent(epoch, Settlement{
			Response:     "accepted answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}),
	)
	// Assert the accepted generation remains eligible to commit the result.
	require.NoError(t, <-acceptance.Ack)
	require.Equal(t, epoch, a.epoch)
	require.Equal(t, state.Completed, a.view.Outcome.OrEmpty())
	require.Equal(t, "accepted answer", a.view.Response.OrEmpty())
}

// TestOverlapPublishesOnlyCommittedDecision verifies that the complete decision is one publication.
func TestOverlapPublishesOnlyCommittedDecision(t *testing.T) {
	t.Parallel()
	// Arrange an active turn and a candidate whose earlier input intent is already committed.
	view := state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "overlap",
		Status:      state.Running,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	}
	a, repo, reply := newFaultActor(t, view)
	a.prompt = "follow-up"
	wake := a.manager.subscribe()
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
			return u.Event == state.TurnFinished && u.View.LastSeq == 6 && u.PromptNumber == 1 &&
				u.View.Failure.OrEmpty().Message == cause.Error()
		}),
		gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnAccepted && u.View.LastSeq == 7 && u.PromptNumber == 2 &&
				u.View.Outcome.IsNone() && u.Prompt == a.prompt
		}),
		gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.View.LastSeq == 8 && u.PromptNumber == 2 &&
				u.View.Status == state.Suspended && u.View.Failure.OrEmpty().Message == cause.Error()
		}),
	).Return(nil)
	// Act on a native acknowledgment that cannot be attributed to an independent run.
	err := a.failOverlappingTurns(t.Context(), cause)
	// Assert the caller sees the failure and only the final view is published.
	require.NoError(t, err)
	require.EqualError(t, (<-reply).err, cause.Error())
	require.Equal(t, int64(8), a.view.LastSeq)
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
	a, repo, reply := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "overlap",
		Status:      state.Running,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	writeErr := errors.New("original write error")
	attributionErr := errors.New("could not attribute the two runs")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(writeErr)

	// Act on a native acknowledgment that cannot be attributed to an independent run.
	err := a.failOverlappingTurns(t.Context(), attributionErr)

	// Assert the operator-facing fault and command error keep both causes and their own delivery facts.
	require.ErrorIs(t, err, writeErr)
	view := a.manager.faults["sf-7"]
	require.Equal(t, int64(5), view.LastSeq)
	expected := state.FailureError{
		Code:           codeStorage,
		Message:        errors.Join(writeErr, attributionErr).Error(),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	require.Equal(t, expected, view.Failure.OrEmpty())
	expected.Uncertain = true
	require.Equal(t, expected, (<-reply).err)
}

// TestWriteFaultSeparatesCurrentTurnAndCandidate verifies each reply and view keeps its own delivery facts.
func TestWriteFaultSeparatesCurrentTurnAndCandidate(t *testing.T) {
	t.Parallel()
	// Arrange failures while writing progress or recording the conclusion of the pending candidate.
	cases := []struct {
		name           string
		candidateErr   error
		uncertain      bool
		mayHaveEffects bool
	}{
		{name: "active output write", candidateErr: nil, uncertain: true, mayHaveEffects: false},
		{name: "uncertain candidate", candidateErr: context.Canceled, uncertain: true, mayHaveEffects: false},
		{
			name:           "refused candidate",
			candidateErr:   RefusalError{Cause: errors.New("known refusal")},
			uncertain:      false,
			mayHaveEffects: false,
		},
		{
			name:           "handled candidate",
			candidateErr:   HandledInputError{Cause: errors.New("extension handled input")},
			uncertain:      false,
			mayHaveEffects: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, repo, reply := newFaultActor(t, state.View{
				ID:          "sf-7",
				LocalID:     "sf-1",
				Agent:       "worker",
				Description: "test",
				Status:      state.Running,
				LastSeq:     5,
				HasRuntime:  false,
				Outcome:     mo.None[state.Outcome](),
				Response:    mo.None[string](),
				Failure:     mo.None[state.FailureError](),
			})
			writeErr := errors.New("original write error")
			repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(writeErr)
			// Act on a failed commit while a different attempted prompt still awaits a reply.
			if tc.candidateErr == nil {
				require.ErrorIs(t, a.recordOutput(t.Context(), NewOutputEvent(a.epoch, state.Progress{})), writeErr)
			} else {
				require.ErrorIs(
					t,
					a.recordSubmissionFailure(t.Context(), a.submissionFailure(tc.candidateErr), ""),
					writeErr,
				)
			}
			// Assert the submitted prompt's facts are not shown against the accepted turn.
			var sendFault state.FailureError
			require.ErrorAs(t, (<-reply).err, &sendFault)
			require.Equal(t, tc.uncertain, sendFault.Uncertain)
			require.Equal(t, tc.mayHaveEffects, sendFault.MayHaveEffects)
			stored := a.manager.faults[a.view.ID]
			require.Equal(t, int64(5), stored.LastSeq)
			fault := stored.Failure.OrEmpty()
			require.Equal(t, codeStorage, fault.Code)
			require.False(t, fault.Uncertain)
			require.False(t, fault.MayHaveEffects)
			require.Contains(t, fault.Message, writeErr.Error())
			if tc.candidateErr != nil {
				require.Contains(t, sendFault.Message, tc.candidateErr.Error())
				require.Contains(t, fault.Message, tc.candidateErr.Error())
			}
		})
	}
}

// TestLossSeparatesActiveTurnAndPendingCandidate verifies the two delivery scopes when no stop has canceled the send.
func TestLossSeparatesActiveTurnAndPendingCandidate(t *testing.T) {
	t.Parallel()
	// Arrange a still-running accepted turn and an attempted but unanswered follow-up.
	a, repo, reply := newFaultActor(t, state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "loss",
		Status:      state.Running,
		LastSeq:     5,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	cause := errors.New("original native exit")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.SubmissionFailed && u.EventPromptNumber == 2 && u.PromptNumber == 1 &&
				u.SubmissionFailure.OrEmpty().Uncertain && u.SubmissionFailure.OrEmpty().Message == cause.Error()
		})),
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == state.TurnFinished && u.EventPromptNumber == 1 && u.PromptNumber == 1 &&
				!u.View.Failure.OrEmpty().Uncertain && u.View.Failure.OrEmpty().Message == cause.Error()
		})),
	)
	// Act on a process exit reaching the actor before a submission result or abort.
	a.applyEvent(t.Context(), NewExitEvent(a.epoch, cause))
	// Assert the candidate receives the uncertainty; the original failure retains its actual cause.
	var sendFault state.FailureError
	require.ErrorAs(t, (<-reply).err, &sendFault)
	require.True(t, sendFault.Uncertain)
	require.False(t, a.view.Failure.OrEmpty().Uncertain)
}

// TestNonResumableSettlementTransitionsToErrorAndDetaches verifies poisoned settlement detaches and blocks send.
func TestNonResumableSettlementTransitionsToErrorAndDetaches(t *testing.T) {
	t.Parallel()
	// Arrange a running actor with a live handle and attach hint.
	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-12",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "poisoned",
		Status:      state.Running,
		LastSeq:     4,
		HasRuntime:  true,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	ctrl := gomock.NewController(t)
	a.handle = NewMockAgentHandle(ctrl)
	a.adapter = NewMockDriver(ctrl)
	a.manager.setAttachHint(a.view.ID, state.AttachHint{
		SocketPath: "/tmp/sock",
		PaneID:     "%1",
	})
	oldEpoch := a.epoch
	cause := errors.New("conversation state corrupted\nThis session cannot be resumed.")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
		failure := u.View.Failure.OrEmpty()
		return u.Event == state.TurnFinished &&
			u.View.Status == state.Error &&
			u.View.Outcome.OrEmpty() == state.Failed &&
			failure.Code == codeCorrupted &&
			failure.Message == cause.Error()
	})).Return(nil)

	// Act by applying a non-resumable TurnSettled failure event.
	a.applyEvent(t.Context(), NewSettlementEvent(oldEpoch, Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      false,
		NonResumable: true,
	}))

	// Assert status is error, handle is detached for release, attach hint is cleared, and follow-up send is rejected.
	require.Equal(t, state.Error, a.view.Status)
	require.Equal(t, codeCorrupted, a.view.Failure.OrEmpty().Code)
	require.NotEqual(t, oldEpoch, a.epoch)
	require.NotNil(t, a.release)
	require.Equal(t, releaseFailure, a.release.reason)
	require.Empty(t, a.manager.hints[a.view.ID])
	sendErr := a.canSubmit(sendCommand)
	require.Equal(
		t,
		mcp.SessionNotResumable.WithCause(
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

	a, repo, _ := newFaultActor(t, state.View{
		ID:          "sf-15",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "verify",
		Status:      state.Running,
		LastSeq:     4,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	})
	cause := errors.New("backend verification required\nVerification URL: https://example.com/verify")
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(nil)

	// Act by settling a resumable failed turn.
	a.applyEvent(t.Context(), NewSettlementEvent(a.epoch, Settlement{
		Response:     "",
		Failure:      cause,
		Stopped:      false,
		NonResumable: false,
	}))

	// Assert status remains idle with turn_failed and daemon warning log includes session_id, code, status, and error.
	require.Equal(t, state.Idle, a.view.Status)
	require.Nil(t, a.release)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "WARN", entry["level"])
	require.Equal(t, "sf-15", entry["session_id"])
	require.Equal(t, codeTurn, entry["code"])
	require.Equal(t, string(state.Idle), entry["status"])
	require.Equal(t, cause.Error(), entry["error"])
}

// newFaultActor prepares a single-turn actor without a process, transport or real storage.
func newFaultActor(t *testing.T, view state.View) (*actor, *MockSessionRepository, <-chan commandResult) {
	t.Helper()
	repo := NewMockSessionRepository(gomock.NewController(t))
	_, cancelHandle := context.WithCancel(t.Context())
	_, cancelSubmit := context.WithCancel(t.Context())
	t.Cleanup(cancelHandle)
	t.Cleanup(cancelSubmit)
	reply := make(chan commandResult, 1)
	a := newActor(New(repo, nil, nil, nil), view)
	a.epoch = a.manager.epochs.Add(1)
	a.saved.PromptNumber = 1
	a.attempted = true
	a.startReply = reply
	a.cancelHandle, a.cancelSubmit = cancelHandle, cancelSubmit
	return a, repo, reply
}

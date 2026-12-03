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

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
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
	require.EqualError(t, <-reply, "original write fault!\nbackend refused!\nsecond line.")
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
			Outcome:     mo.Some(state.Completed),
			Response:    mo.Some("settled answer"),
			Failure:     mo.None[state.FailureError](),
		},
	)
	a.accepted = true
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(errors.New("original write fault!"))
	// Act on backend exit and then on a durability event from the detached epoch.
	oldEpoch := a.epoch
	err := a.processExit(t.Context(), errors.New("original backend exit!"))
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
	require.NoError(t, <-reply)
	a.failJob(t.Context(), context.DeadlineExceeded)
	a.applyEvent(t.Context(), NewSettlementEvent(epoch, Settlement{Response: "accepted answer", Failure: nil}))
	// Assert the accepted generation remains eligible to commit the result.
	require.NoError(t, <-acceptance.Ack)
	require.Equal(t, epoch, a.epoch)
	require.Equal(t, state.Completed, a.view.Outcome.OrEmpty())
	require.Equal(t, "accepted answer", a.view.Response.OrEmpty())
}

// newFaultActor prepares a single-turn actor without a process, transport or real storage.
func newFaultActor(t *testing.T, view state.View) (*actor, *MockSessionRepository, <-chan error) {
	t.Helper()
	repo := NewMockSessionRepository(gomock.NewController(t))
	_, cancelHandle := context.WithCancel(t.Context())
	_, cancelSubmit := context.WithCancel(t.Context())
	t.Cleanup(cancelHandle)
	t.Cleanup(cancelSubmit)
	reply := make(chan error, 1)
	a := &actor{
		manager:      New(repo, nil, nil, nil),
		view:         view,
		epoch:        1,
		prompt:       "",
		attempted:    true,
		accepted:     false,
		startedAt:    time.Time{},
		startReply:   reply,
		cancelHandle: cancelHandle,
		cancelSubmit: cancelSubmit,
	}
	return a, repo, reply
}

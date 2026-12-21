//go:build !integration

package execution

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestEvictDeletedRetiresFaultedActor checks an idle pinned actor exits with every mailbox waiter settled.
func TestEvictDeletedRetiresFaultedActor(t *testing.T) {
	t.Parallel()
	// Arrange a resource-free actor pinned by an older storage failure with mailbox waiters.
	svc := New(nil, nil, nil, nil, nil, nil, nil)
	state := execution.Reserve("sf-1")
	state.Status = execution.Error
	state.Failure = mo.Some(execution.FailureError{
		Code:           codeStorage,
		Cause:          errors.New("write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	})
	a := newActor(svc, delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		State:              state,
		ResultAttempt:      mo.None[int64](),
		LocalID:            "first",
		Agent:              "fixture",
		Description:        "",
	})
	queued := newCommand(sendCommand, "follow-up")
	a.pending = append(a.pending, queued)
	waiting := newCommand(startCommand, "first")
	a.startReply = waiting.reply
	svc.resident[state.ID] = a
	svc.actors.Add(1)

	// Act by delivering deletion before allowing the actor to examine its mailbox.
	retired := make(chan struct{})
	go func() {
		svc.EvictDeleted([]string{state.ID})
		close(retired)
	}()
	<-a.wake
	go a.run(t.Context())
	<-retired

	// Assert the actor has exited and did not leave pending callers behind.
	require.False(t, svc.hasResident(state.ID))
	select {
	case <-a.done:
	default:
		t.Fatal("actor still running")
	}
	for _, cmd := range []command{queued, waiting} {
		select {
		case result := <-cmd.reply:
			require.ErrorIs(t, result.err, errClosing)
		default:
			t.Fatal("actor left a caller waiting")
		}
	}
}

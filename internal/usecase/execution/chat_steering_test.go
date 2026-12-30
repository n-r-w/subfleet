//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestManagedSteeringUncertain commits an action diagnostic before settlement, including after a Stop fence.
func TestManagedSteeringUncertain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		stopping bool
	}{{"active stream", false}, {"stop drain", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an acknowledged turn with an admitted steer and a live handle.
			ctrl := gomock.NewController(t)
			store := NewMockManagedRepository(ctrl)
			live := NewMockLivePublisher(ctrl)
			var a chatActor
			a.id, a.epoch = "chat", 4
			a.manager = &Service{}
			a.manager.managed.services.Store = store
			a.manager.live = live
			a.handle = NewMockAgentHandle(ctrl)
			handle := a.handle
			a.record.State.ID, a.record.State.Epoch = a.id, a.epoch
			a.record.State.Status, a.record.State.Delivery = chat.Working, execution.Acknowledged
			a.record.State.Stopping = tc.stopping
			a.record.State.Version.AttemptID = 3
			var steer chat.Action
			steer.ID, steer.Kind, steer.AttemptID = "steer", chat.Steer, 3
			a.record.State.Active = mo.Some(steer)
			cause := errors.New("native tool omitted an attachment")
			commit := func(check func(ManagedChange), times int) *gomock.Call {
				return store.EXPECT().ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), gomock.Any()).DoAndReturn(
					func(_ context.Context, _ string, _ mo.Option[chat.Intent], decide ChatDecision) (chat.Receipt, bool, error) {
						c, err := decide(a.record)
						check(c)
						return chat.Receipt{}, err == nil, err
					}).
					Times(times)
			}
			gomock.InOrder(
				commit(func(c ManagedChange) { require.Empty(t, c) }, 2),
				commit(func(c ManagedChange) {
					require.Equal(t, chat.Uncertain, c.ActionResult)
					require.Equal(t, cause.Error(), c.ActionError)
					require.False(t, c.Revoke)
					require.Equal(t, chat.Working, c.Record.State.Status)
				}, 1),
				commit(func(c ManagedChange) {
					require.Empty(t, c.ActionResult)
					require.Equal(t, execution.TurnFinished, c.Event)
				}, 1),
			)
			live.EXPECT().ExecutionCommitted(a.id).Times(2)
			send := func(epoch uint64, attempt int64, id string) error {
				ev := NewBarrierEvent(SteeringUncertain, epoch).ForAttempt(attempt)
				ev.ItemID, ev.Cause = id, cause
				a.respond(t.Context(), ev)
				return <-ev.Ack
			}

			// Act by observing a late epoch, late attempt, and unrelated action first.
			require.ErrorIs(t, send(2, 3, steer.ID), ErrStaleHandle)
			require.ErrorIs(t, send(4, 2, steer.ID), ErrStaleHandle)
			require.ErrorIs(t, send(4, 3, "other"), ErrStaleHandle)
			// Assert none consumed the pending steer.
			require.Equal(t, steer, a.record.State.Active.OrEmpty())

			// Act on the ordered omission barrier.
			require.NoError(t, send(4, 3, steer.ID))
			// Assert only the action finished, with the turn and handle still active.
			require.True(t, a.record.State.Active.IsNone())
			require.Equal(t, execution.Acknowledged, a.record.State.Delivery)
			require.Same(t, handle, a.handle)

			// Act on the immediately following settlement.
			terminal := NewSettlementEvent(4, execution.Settlement{
				Response:     "done",
				Failure:      nil,
				Stopped:      tc.stopping,
				NonResumable: false,
			}).ForAttempt(3)
			terminal.Ack = make(chan error, 1)
			a.respond(t.Context(), terminal)
			// Assert settlement succeeds without overwriting the completed action.
			require.NoError(t, <-terminal.Ack)
		})
	}
}

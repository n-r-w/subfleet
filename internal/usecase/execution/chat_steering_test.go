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

// TestSteeringGrant fences stale preflight and prevents a second grant for the same correction.
func TestSteeringGrant(t *testing.T) {
	t.Parallel()
	// Arrange an acknowledged original reply and a frozen job snapshot.
	a, r, head := steeringScenario()
	effect := NewBarrierEvent(TurnEffect, uint64(r.State.Epoch)).ForAttempt(head.AttemptID)
	effect.ItemID = head.ID

	// Act on a newer saved revision, then on a newer capability publication alone.
	changed := r
	newHead := head
	newHead.EditRevision++
	changed.HeadCorrection = mo.Some(newHead)
	_, err := a.eventChange(changed, effect)
	// Assert neither stale preflight can authorize the write.
	require.ErrorIs(t, err, ErrStaleHandle)
	changed = r
	changed.State.Controls.Capabilities.Revision++
	_, err = a.eventChange(changed, effect)
	require.ErrorIs(t, err, ErrStaleHandle)

	// Act after preflight validates again against the new capabilities.
	a.steering.capabilityRevision = changed.State.Controls.Capabilities.Revision
	grant, err := a.eventChange(changed, effect)
	// Assert one authorization is possible; the updated state rejects a duplicate.
	require.NoError(t, err)
	require.Equal(t, head.ID, grant.AuthorizeCorrection)
	_, err = a.eventChange(grant.Record, effect)
	require.ErrorIs(t, err, ErrStaleHandle)
}

// TestSteeringWorkerKeepsAuthorizedSlot leaves a granted worker running while its evidence drains.
func TestSteeringWorkerKeepsAuthorizedSlot(t *testing.T) {
	t.Parallel()
	// Arrange a correction already resolved in storage while its authorized worker is still running.
	a, r, head := steeringScenario()
	head.Disposition, head.WriteAuthorized = chat.Done, true
	r.HeadCorrection, r.TargetCorrection = mo.None[chat.Correction](), mo.Some(head)
	workerCtx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	a.cancelWork = cancel
	a.id = r.State.ID
	a.manager = &Service{}
	store := NewMockManagedRepository(gomock.NewController(t))
	a.manager.managed.services.Store = store
	store.EXPECT().ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), mo.Some(head.ID), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (chat.Receipt, bool, error) {
			_, err := decide(r)
			return chat.Receipt{}, false, err
		})

	// Act on a scheduling wake before the provider worker has returned.
	a.refreshSteering(t.Context())
	// Assert the worker can finish its ordered cleanup before the next dispatch.
	require.NoError(t, workerCtx.Err())
}

// TestSteeringBlockBoundary requires both resolution and a logical assistant block closure.
func TestSteeringBlockBoundary(t *testing.T) {
	t.Parallel()
	for _, deliveryFirst := range []bool{false, true} {
		// Arrange a granted correction observed during an open block.
		a, r, head := steeringScenario()
		head.WriteAuthorized = true
		r.HeadCorrection = mo.Some(head)
		var progress execution.Progress
		progress.Kind, progress.Text = execution.Text, "answer prefix"
		output := NewOutputEvent(uint64(r.State.Epoch), progress).ForAttempt(head.AttemptID)
		output.ItemID = "answer"
		_, err := a.eventChange(r, output)
		require.NoError(t, err)
		proof := NewBarrierEvent(SteeringDelivered, uint64(r.State.Epoch)).ForAttempt(head.AttemptID)
		proof.ItemID = head.ID
		final := mo.None[execution.Progress]()
		if deliveryFirst {
			progress.Text = "full answer"
			final = mo.Some(progress)
		}
		closeBlock := NewBlockClosedEvent(uint64(r.State.Epoch), head.AttemptID, output.ItemID, final)
		steps := []DriverEvent{closeBlock, proof}
		if deliveryFirst {
			steps = []DriverEvent{proof, closeBlock}
		}

		// Act and assert that the writer evaluates placement only between blocks.
		for _, event := range steps {
			c, err := a.eventChange(r, event)
			require.NoError(t, err)
			if event.Kind == BlockClosed {
				if deliveryFirst {
					require.Equal(t, progress.Text, c.Item.Text)
				} else {
					require.Empty(t, c.Event)
				}
			} else {
				require.Equal(t, chat.Done, c.ActionResult)
			}
			require.Equal(t, event.Kind == BlockClosed || !deliveryFirst, c.PlaceCorrections)
			r = c.Record
		}
	}
}

// steeringScenario supplies one ordinary reply and its selected saved correction.
func steeringScenario() (chatActor, ManagedRecord, chat.Correction) {
	var a chatActor
	var r ManagedRecord
	var head chat.Correction
	a.epoch, r.State.Epoch, r.State.Version.AttemptID = 2, 2, 3
	r.State.ID, r.State.Status, r.State.Delivery = "task", chat.Working, execution.Acknowledged
	r.State.Controls.Capabilities.Revision, r.State.Controls.Capabilities.Steer = 7, true
	head.ID, head.Kind, head.AttemptID, head.Disposition = "correction", chat.Steer, 3, chat.Admitted
	r.State.Active, r.HeadCorrection = mo.Some(head.Action), mo.Some(head)
	a.steering = steeringJob{
		operationID:        head.ID,
		epoch:              a.epoch,
		attemptID:          head.AttemptID,
		editRevision:       0,
		capabilityRevision: 7,
	}
	return a, r, head
}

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
			a.record.HeadCorrection = mo.Some(chat.Correction{
				Action:          steer,
				EditOwner:       "",
				EditRevision:    0,
				WriteAuthorized: true,
				Disposition:     chat.Admitted,
				Diagnostic:      "",
			})
			cause := errors.New("native tool omitted an attachment")
			commit := func(check func(ManagedChange), times int) *gomock.Call {
				return store.EXPECT().
					ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
					DoAndReturn(
						func(
							_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
						) (chat.Receipt, bool, error) {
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

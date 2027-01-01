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

	// Act on a newer saved revision.
	changed := r
	newHead := head
	newHead.EditRevision++
	changed.HeadCorrection = mo.Some(newHead)
	_, err := a.eventChange(changed, effect)
	// Assert stale preflight cannot authorize the write after an edit.
	require.ErrorIs(t, err, ErrStaleHandle)

	// Act on a newer capability publication alone.
	changed = r
	changed.State.Controls.Capabilities.Revision++
	_, err = a.eventChange(changed, effect)
	// Assert stale preflight cannot authorize the write after capabilities change.
	require.ErrorIs(t, err, ErrStaleHandle)

	// Act after preflight validates again against the new capabilities.
	a.steering.capabilityRevision = changed.State.Controls.Capabilities.Revision
	grant, err := a.eventChange(changed, effect)
	// Assert authorization succeeds against the current capabilities.
	require.NoError(t, err)
	require.Equal(t, head.ID, grant.AuthorizeCorrection)

	// Act by retrying the grant against the updated state.
	_, err = a.eventChange(grant.Record, effect)
	// Assert the updated state rejects a duplicate grant.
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
		) (ChangeResult, error) {
			c, err := decide(r)
			return decidedResult(r, c, chat.Receipt{}), err
		})

	// Act on a scheduling wake before the provider worker has returned.
	a.refreshSteering(t.Context())
	// Assert the worker can finish its ordered cleanup before the next dispatch.
	require.NoError(t, workerCtx.Err())
}

// TestStopDrainsSubmissionRefusal keeps definitive non-delivery and does not claim queued work.
func TestStopDrainsSubmissionRefusal(t *testing.T) {
	t.Parallel()
	// Arrange a fenced dispatch and a driver interrupt carrying a matching refusal.
	var a chatActor
	a.id, a.epoch = "chat", 2
	a.record.State.ID, a.record.State.Epoch = a.id, a.epoch
	a.record.State.Status, a.record.State.Delivery, a.record.State.Stopping = chat.Working, execution.Dispatching, true
	a.record.State.Version.AttemptID = 3
	a.record.State.Queue = []chat.Message{a.record.State.NewMessage("later", nil)}
	cause := errors.New("provider refused the prompt")
	refusal := NewBarrierEvent(SubmissionRejected, uint64(a.epoch)).ForAttempt(a.record.State.Version.AttemptID)
	refusal.Ack, refusal.Cause = nil, cause
	ctrl := gomock.NewController(t)
	store, live, handle := NewMockManagedRepository(ctrl), NewMockLivePublisher(ctrl), NewMockAgentHandle(ctrl)
	a.manager = &Service{}
	a.manager.managed.services.Store, a.manager.live, a.handle = store, live, handle
	handle.EXPECT().Interrupt(gomock.Cond(func(ctx context.Context) bool {
		_, bounded := ctx.Deadline()
		return bounded
	})).Return([]DriverEvent{refusal}, nil)
	var commits []ManagedChange
	store.EXPECT().ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(a.record)
			if c.Record.State.ID != "" {
				commits = append(commits, c)
			}
			return decidedResult(a.record, c, chat.Receipt{}), err
		},
	).
		Times(3)
	live.EXPECT().ExecutionCommitted(a.id).Times(2)

	// Act by interrupting and applying final Stop cleanup.
	a.interrupt(t.Context())

	// Assert one terminal refusal with the original diagnostic, followed only by release.
	require.NoError(t, a.stopErr)
	require.Len(t, commits, 2)
	require.Equal(t, execution.TurnFinished, commits[0].Event)
	require.Equal(t, chat.Failed, commits[0].FinishInput)
	require.Equal(t, cause.Error(), commits[0].Item.Diagnostic)
	require.True(t, commits[0].Revoke)
	require.Empty(t, commits[1].FinishInput)
	require.True(t, commits[0].Following.IsNone())
	require.Equal(t, execution.Refused, a.record.State.Delivery)
	require.Equal(t, cause.Error(), a.record.State.Diagnostic)
	require.Equal(t, int64(3), a.record.State.Version.AttemptID)
	require.Len(t, a.record.State.Queue, 1)
}

// TestSteeringWaitEndsWithTarget checks closure and final settlement while a preflight is waiting.
func TestSteeringWaitEndsWithTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		kind       DriverEventKind
		authorized bool
	}{
		{"closure", TargetClosed, false},
		{"settlement without successor", TurnSettled, false},
		{"authorized drain", TargetClosed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a worker waiting on its own context and a matching durable correction.
			a, r, head := steeringScenario()
			head.WriteAuthorized = tc.authorized
			r.HeadCorrection = mo.Some(head)
			r.State.Stopping = tc.authorized
			a.id, a.record, a.busy = r.State.ID, r, true
			workerCtx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			a.cancelWork = cancel
			ctrl := gomock.NewController(t)
			store, live := NewMockManagedRepository(ctrl), NewMockLivePublisher(ctrl)
			a.manager = &Service{}
			a.manager.managed.services.Store, a.manager.live = store, live
			store.EXPECT().
				ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), gomock.Any(), gomock.Any()).
				DoAndReturn(
					func(
						_ context.Context, _ string, _ mo.Option[chat.Intent], target mo.Option[string], decide ChatDecision,
					) (ChangeResult, error) {
						current := a.record
						if target.IsSome() {
							current.TargetCorrection = mo.Some(head)
						}
						c, err := decide(current)
						return decidedResult(current, c, chat.Receipt{}), err
					},
				).
				MinTimes(1).
				MaxTimes(2)
			live.EXPECT().ExecutionCommitted(a.id)
			event := NewBarrierEvent(tc.kind, uint64(a.epoch)).ForAttempt(head.AttemptID)
			if tc.kind == TurnSettled {
				event.Result = mo.Some(execution.Settlement{})
			}

			// Act on the ordered observation before the worker returns.
			require.NoError(t, a.observe(t.Context(), event))
			// Assert the ungranted wait exits immediately without interrupting an authorized write.
			if tc.authorized {
				require.NoError(t, workerCtx.Err())
			} else {
				require.ErrorIs(t, workerCtx.Err(), context.Canceled)
			}
		})
	}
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

		for _, event := range steps {
			// Act on each ordered driver event.
			c, err := a.eventChange(r, event)
			// Assert the writer evaluates placement only between blocks.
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
						) (ChangeResult, error) {
							c, err := decide(a.record)
							check(c)
							return decidedResult(a.record, c, chat.Receipt{}), err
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

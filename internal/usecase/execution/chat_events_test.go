//go:build !integration

package execution

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestReopenedCapabilities keeps the last snapshot for display but only trusts this handle at readiness.
func TestReopenedCapabilities(t *testing.T) {
	t.Parallel()
	// Arrange a previously active handle with a higher discovery revision.
	var r ManagedRecord
	r.State.Controls.Capabilities.Revision = 8
	r.State.Controls.Capabilities.ImageBytes = 100
	released := releaseChat(r).Record
	require.Equal(t, r.State.Controls.Capabilities, released.State.Controls.Capabilities)
	released.State.Status = chat.Starting

	// Act without a new discovery event.
	ready, err := (&chatActor{}).readyChat(released)
	// Assert the old image budget cannot authorize dispatch.
	require.NoError(t, err)
	require.Empty(t, ready.Record.State.Controls.Capabilities)

	// Act with a lower first revision followed by a duplicate from the same handle.
	a := &chatActor{}
	var caps chat.Capabilities
	caps.Revision = 1
	caps.ImageBytes = 50
	caps.Steer = true
	first, err := a.replaceCapabilities(released, caps)
	require.NoError(t, err)
	caps.ImageBytes = 10
	duplicate, err := a.replaceCapabilities(first.Record, caps)
	require.NoError(t, err)
	ready, err = a.readyChat(first.Record)
	// Assert the first revision wins and unsupported steering is removed.
	require.NoError(t, err)
	require.Empty(t, duplicate)
	require.EqualValues(t, 50, ready.Record.State.Controls.Capabilities.ImageBytes)
	require.False(t, ready.Record.State.Controls.Capabilities.Steer)

	// Arrange an edit completed while reopening the idle session.
	pending := first.Record
	item := pending.State.NewMessage("waiting", nil)
	pending.State.Queue = []chat.Message{item}
	// Act once the new handle becomes ready.
	ready, err = a.readyChat(pending)
	// Assert the unheld message starts without a second operator action.
	require.NoError(t, err)
	require.Equal(t, []chat.Message{item}, ready.Record.Messages)
	require.Equal(t, execution.Preparing, ready.Record.State.Delivery)
}

// TestStopAfterDispatchKeepsProvisionalChatResumable verifies stopping after dispatch
// without a durable native ID keeps the chat resumable and preserves ProvisionalID.
func TestStopAfterDispatchKeepsProvisionalChatResumable(t *testing.T) {
	t.Parallel()

	// Arrange a first send past the barrier with a provisional target and no durable native ID.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("provisional-1"))
	require.NoError(t, err)
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)

	// Act before acknowledgment.
	stopped := stopChat(sent.Record, nil, mo.None[string]()).Record

	// Assert cancellation keeps the chat openable and sendable with ProvisionalID preserved.
	require.Equal(t, execution.Canceled, stopped.State.Delivery)
	require.False(t, stopped.State.Blocked)
	require.True(t, stopped.State.CanOpen())
	require.True(t, stopped.State.CanSend())
	require.Equal(t, mo.Some("provisional-1"), stopped.ProvisionalID)
	require.Empty(t, stopped.NativeID)
}

// TestNonResumableSettlementKeepsChatOpenable verifies a NonResumable settlement revokes
// the broken handle without permanently blocking or rewriting the diagnostic.
func TestNonResumableSettlementKeepsChatOpenable(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged turn with a durable native conversation.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native-1"))
	require.NoError(t, err)
	sent.Record.acknowledge()
	cause := errors.New("poisoned session")
	event := NewSettlementEvent(1, execution.Settlement{
		Failure:      cause,
		Response:     "",
		Stopped:      false,
		NonResumable: true,
	}).ForAttempt(sent.Record.State.Version.AttemptID)

	// Act by applying the non-resumable settlement.
	changed, err := settlementChange(sent.Record, event)

	// Assert the handle is revoked and marked failed while remaining resumable with the exact cause.
	require.NoError(t, err)
	require.True(t, changed.Revoke)
	require.Equal(t, chat.Failed, changed.Record.State.Status)
	require.False(t, changed.Record.State.Blocked)
	require.True(t, changed.Record.State.CanOpen())
	require.Equal(t, cause.Error(), changed.Record.State.Diagnostic)
	require.Equal(t, cause.Error(), changed.Item.Diagnostic)
}

// TestHandleCloseFailureKeepsChatResumable verifies a cleanup failure reports the cause
// without permanently locking the chat.
func TestHandleCloseFailureKeepsChatResumable(t *testing.T) {
	t.Parallel()

	// Arrange an idle chat with a durable native conversation.
	var r ManagedRecord
	r.NativeID = "native-1"
	r.State.Status = chat.Ready
	cause := errors.New("close failed")

	// Act by failing the chat on handle close.
	changed := failChat(r, cause)

	// Assert the chat stays openable with the exact cleanup diagnostic.
	require.True(t, changed.Revoke)
	require.Equal(t, chat.Failed, changed.Record.State.Status)
	require.False(t, changed.Record.State.Blocked)
	require.True(t, changed.Record.State.CanOpen())
	require.Equal(t, cause.Error(), changed.Record.State.Diagnostic)
	require.Equal(t, cause.Error(), changed.Item.Diagnostic)
}

// TestBackendSessionBoundIdempotentClearsProvisional verifies binding a matching native ID
// is a no-op and binding an unbound record promotes NativeID and clears ProvisionalID.
func TestBackendSessionBoundIdempotentClearsProvisional(t *testing.T) {
	t.Parallel()

	// Arrange a starting record with a provisional ID and no confirmed native ID.
	var r ManagedRecord
	r.State.Status = chat.Starting
	r.ProvisionalID = mo.Some("native-1")

	// Act by binding the provisional ID.
	bound, err := handleEvent(r, NewBackendBoundEvent(1, "native-1"))

	// Assert NativeID is set and ProvisionalID is cleared.
	require.NoError(t, err)
	require.Equal(t, "native-1", bound.Record.NativeID)
	require.True(t, bound.Record.ProvisionalID.IsAbsent())

	// Act again with the same native ID.
	repeat, err := handleEvent(bound.Record, NewBackendBoundEvent(1, "native-1"))

	// Assert the duplicate bind is an idempotent no-op.
	require.NoError(t, err)
	require.Empty(t, repeat.Event)
}

// TestStopChatRetained keeps a live handle ready when stopping an active turn
// and returns no change when the turn already finished.
func TestStopChatRetained(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged in-flight turn on a native conversation.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native-1"))
	require.NoError(t, err)
	sent.Record.acknowledge()

	// Act by settling the stop while retaining the handle.
	retained, err := stopChatRetained(sent.Record)

	// Assert the handle stays ready without revocation and reports stopped.
	require.NoError(t, err)
	require.False(t, retained.Revoke)
	require.Equal(t, chat.Ready, retained.Record.State.Status)
	require.False(t, retained.Record.State.Blocked)
	require.Equal(t, mo.Some(execution.Stopped), retained.Record.State.Outcome)
	require.Equal(t, execution.TurnFinished, retained.Event)

	// Act again after work has settled.
	noop, err := stopChatRetained(retained.Record)

	// Assert no redundant change is emitted.
	require.NoError(t, err)
	require.Empty(t, noop.Event)
}

// TestShutdownAfterStopAdmission preserves the user outcome if shutdown reaches the actor before the stop request.
func TestShutdownAfterStopAdmission(t *testing.T) {
	t.Parallel()
	// Arrange a dispatched turn with a durable stop fence.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native-1"))
	require.NoError(t, err)
	sent.Record.acknowledge()
	sent.Record.State.Stopping = true
	// Act
	settled, err := shutdownChat(sent.Record)
	// Assert the daemon did not classify an admitted intentional stop as a provider failure.
	require.NoError(t, err)
	require.Equal(t, mo.Some(execution.Stopped), settled.Record.State.Outcome)
}

// TestNativeEditRelease completes a command after the owning editor canceled while it ran.
func TestNativeEditRelease(t *testing.T) {
	t.Parallel()
	for _, disposition := range []string{chat.Done, chat.Failed, chat.Uncertain} {
		// Arrange a pending item held for editing and a separate native command.
		var r ManagedRecord
		r.State.Status = chat.Ready
		item := r.State.NewMessage("waiting", nil)
		r.State.Queue = []chat.Message{item}
		var edit chat.Request
		edit.ItemID, edit.Revision, edit.EditOwner = item.ID, item.Revision, "tab"
		_, ok := r.State.MutateQueue(chat.Pause, edit, nil)
		require.True(t, ok)
		var command chat.Request
		command.Text, command.Command = "/fixture args", "/fixture"
		r.State.Controls.Capabilities.Commands = []chat.Command{
			{Name: command.Command, Kind: chat.Standalone, Description: "", Source: "extension"},
		}
		var intent chat.Intent
		intent.ID, intent.Kind = "command", chat.Native
		active, err := admitAction(r, intent, command, nil)
		require.NoError(t, err)
		intent.Kind = chat.CancelEdit
		canceled, err := queueCommand(active.Record, intent, edit, nil)
		require.NoError(t, err)
		require.False(t, canceled.Record.State.Controls.Held())
		require.Len(t, canceled.Record.State.Queue, 1)
		// Act after the ownership check has succeeded but dispatch was busy.
		completed := finishAction(canceled.Record, disposition, "")
		// Assert only successful commands start the queued work.
		require.True(t, completed.Record.State.Active.IsNone())
		if disposition == chat.Done {
			require.Equal(t, execution.Preparing, completed.Record.State.Delivery)
			require.EqualValues(t, 1, completed.Record.State.Version.AttemptID)
			require.Equal(t, []chat.Message{item}, completed.Record.Messages)
			require.Empty(t, completed.Record.State.Queue)
		} else {
			require.Equal(t, []chat.Message{item}, completed.Record.State.Queue)
			require.True(t, completed.Record.State.CanResume())
		}
	}
}

// TestPromptAdmission keeps skills on prompt-only handles and fences a last-moment removal.
func TestPromptAdmission(t *testing.T) {
	t.Parallel()
	// Arrange an idle handle without standalone operations.
	var r ManagedRecord
	r.State.Status = chat.Ready
	caps := &r.State.Controls.Capabilities
	caps.Revision = 2
	caps.Commands = []chat.Command{
		{Name: "/run", Source: "peer", Kind: chat.Standalone, Description: "Run"},
		{Name: "/review", Source: "peer", Kind: chat.PromptBound, Description: "Review"},
	}
	*caps = (&chatActor{}).available(*caps)
	require.Len(t, caps.Commands, 1)
	var i chat.Intent
	i.Kind = chat.Send
	var req chat.Request
	req.Text = "/review task"
	// Act by typing the invocation without a client binding.
	runtime := &managedRuntime{}
	admitted, err := runtime.admitControl(r, i, req, nil)
	require.NoError(t, err)
	// Assert direct Send carries the original guard, including through the final barrier.
	req.Binding = admitted.Record.Messages[0].Binding
	require.True(t, req.Binding.IsSome())
	// Act across a reopen and a settings refresh without changing the skill.
	state := &admitted.Record.State
	state.Epoch++
	state.Controls.Capabilities.Revision++
	// Assert the frozen skill still passes, but ordinary text cannot become a skill.
	require.NoError(t, state.CheckPrompts(admitted.Record.Messages))
	ordinary := admitted.Record.Messages[0]
	ordinary.Binding = mo.None[chat.PromptBinding]()
	require.ErrorIs(t, state.CheckPrompts([]chat.Message{ordinary}), chat.ErrStalePrompt)

	// Act with a changed kind, then remove the skill before the final barrier.
	state.Controls.Capabilities.Commands = []chat.Command{
		{Name: "/review", Source: "peer", Kind: chat.Standalone, Description: "Review"},
	}
	require.ErrorIs(t, state.CheckPrompts(admitted.Record.Messages), chat.ErrStalePrompt)
	state.Controls.Capabilities.Commands = nil
	_, err = inputBarrier(admitted.Record, mo.None[string]())
	require.ErrorIs(t, err, chat.ErrStalePrompt)
	// Arrange the store returning the final decision rejection to the actor.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	signals := NewMockChatSignals(ctrl)
	var actor chatActor
	actor.manager = &Service{}
	actor.manager.managed.services.Store = store
	actor.manager.managed.services.Signals = signals
	actor.epoch = 1
	store.EXPECT().
		ChangeChat(t.Context(), actor.id, mo.None[chat.Intent](), gomock.Any()).
		Return(chat.Receipt{}, false, err)
	barrier := NewBarrierEvent(GuidedInputSent, 1).ForAttempt(1)
	// Act through the same acknowledgement channel used by the waiting driver.
	actor.respond(t.Context(), barrier)
	// Assert the rejection reaches the job without publishing a fault or stopping the pump.
	require.ErrorIs(t, <-barrier.Ack, chat.ErrStalePrompt)
	require.NoError(t, actor.fault)
	// Act after the catalog changed and assert even a selected request is rejected.
	caps.Revision++
	_, err = runtime.admitControl(r, i, req, nil)
	require.ErrorIs(t, err, chat.ErrStalePrompt)
}

// TestLateModelOverflow binds a pre-write rejection to the actual submission model.
func TestLateModelOverflow(t *testing.T) {
	t.Parallel()
	for _, explicit := range []bool{false, true} {
		for _, switched := range []bool{true, false} {
			// Arrange a queued turn preparing on A with or without a desired override.
			var r ManagedRecord
			var choice chat.Selection
			choice.Model = "A"
			r.State.Controls.Capabilities.Effective = mo.Some(choice)
			r.State.Controls.Desired = mo.TupleToOption(choice, explicit)
			r.State.Controls.Capabilities.Models = []chat.Model{{Name: "B", Thinking: nil, ModelOnly: true}}
			group := []chat.Message{r.State.NewMessage("one", nil), r.State.NewMessage("two", nil)}
			r = begin(r, group, true)
			var job chatJob
			job.attempt = r.State.Version.AttemptID
			job.model = choice.Model
			job.err = OverflowError{Cause: errors.New("A rejected")}
			if switched {
				var request chat.Request
				request.Choice.Model = "B"
				require.True(t, r.State.Select(request))
			}
			// Act when A's pre-write rejection arrives after the optional model switch.
			failed, err := job.failedSubmission(r)
			// Assert the intact group remains held, but B can resume without another change.
			require.NoError(t, err)
			state := failed.Record.State
			require.True(t, state.Controls.Held())
			require.Equal(t, job.err.Error(), state.Diagnostic)
			require.Len(t, state.Queue, 2)
			for i, m := range group {
				require.Equal(t, m.ID, state.Queue[i].ID)
			}
			require.Equal(t, switched, state.CanResume())
			require.Equal(t, !switched, state.Overflow() != "")
		}
	}
}

// TestSettlementBeforeEvidenceWake keeps a resumable handle when tool evidence precedes its notification.
func TestSettlementBeforeEvidenceWake(t *testing.T) {
	t.Parallel()

	// Arrange a committed tool effect while the input is still dispatching.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native"))
	require.NoError(t, err)
	sent.Record.Evidence = true
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)
	failure := NewSettlementEvent(1, execution.Settlement{
		Failure:      errors.New("resumable failure"),
		Response:     "",
		Stopped:      false,
		NonResumable: false,
	}).ForAttempt(r.State.Version.AttemptID)

	failure.InterruptedAnswerID = mo.Some("answer")
	// Act before the actor receives the evidence wake.
	change, err := settlementChange(sent.Record, failure)

	// Assert the failed instruction was accepted and the same handle remains usable.
	require.NoError(t, err)
	require.Equal(t, execution.Acknowledged, change.Record.State.Delivery)
	require.Equal(t, execution.Failed, change.Record.State.Outcome.MustGet())
	require.Equal(t, failure.InterruptedAnswerID, change.Item.InterruptedAnswerID)
	require.Empty(t, change.Item.ID)
	require.Equal(t, chat.Ready, change.Record.State.Status)
	require.False(t, change.Revoke)
}

//go:build !integration

package execution

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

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
	stopped := stopChat(sent.Record, nil).Record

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

	// Act before the actor receives the evidence wake.
	change, err := settlementChange(sent.Record, failure)

	// Assert the failed instruction was accepted and the same handle remains usable.
	require.NoError(t, err)
	require.Equal(t, execution.Acknowledged, change.Record.State.Delivery)
	require.Equal(t, execution.Failed, change.Record.State.Outcome.MustGet())
	require.Equal(t, chat.Ready, change.Record.State.Status)
	require.False(t, change.Revoke)
}

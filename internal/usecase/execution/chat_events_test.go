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
}

// TestMissingContinuation requires a native identity only once delivery may have occurred.
func TestMissingContinuation(t *testing.T) {
	t.Parallel()
	for _, delivery := range []execution.Attempt{
		execution.Preparing, execution.Refused, execution.Dispatching, execution.Acknowledged, execution.Uncertain,
	} {
		// Arrange an attempt with no durable native ID.
		r := begin(ManagedRecord{}, chat.Message{}, false)
		r.State.Delivery = delivery
		// Act before binding a native conversation.
		missing := r.missingContinuation()
		// Assert only potentially delivered input needs continuity.
		require.Equal(t, delivery != execution.Preparing && delivery != execution.Refused, missing, delivery)
	}
}

// TestStopBeforeDispatch preserves a fresh chat through a content-free reopen and shutdown.
func TestStopBeforeDispatch(t *testing.T) {
	t.Parallel()

	// Arrange a first send that is still starting its handle.
	r := begin(ManagedRecord{}, chat.Message{}, false)
	r.State.Status = chat.Starting

	// Act before dispatch.
	stopped := stopChat(r, nil).Record

	// Assert cancellation did not require a native conversation.
	require.Equal(t, execution.Canceled, stopped.State.Delivery)
	require.False(t, stopped.State.Blocked)
	require.True(t, stopped.State.CanOpen())

	// Act by reopening without sending, then releasing the ready handle again.
	stopped.State.Status = chat.Starting
	ready, err := (&chatActor{}).readyChat(stopped)
	require.NoError(t, err)
	require.Equal(t, chat.Ready, ready.Record.State.Status)
	released, err := shutdownChat(ready.Record)

	// Assert the next send can still start a fresh conversation.
	require.NoError(t, err)
	require.Equal(t, chat.Released, released.Record.State.Status)
	require.False(t, released.Record.State.Blocked)
	require.True(t, released.Record.State.CanSend())
}

// TestStopAfterDispatch blocks a canceled input that may have reached the backend.
func TestStopAfterDispatch(t *testing.T) {
	t.Parallel()

	// Arrange a first send past the barrier without a durable ID.
	r := begin(ManagedRecord{}, chat.Message{}, false)
	sent, err := inputBarrier(r, mo.None[string]())
	require.NoError(t, err)
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)

	// Act before acknowledgment.
	stopped := stopChat(sent.Record, nil).Record

	// Assert cancellation preserves the continuity requirement.
	require.Equal(t, execution.Canceled, stopped.State.Delivery)
	require.True(t, stopped.State.Blocked)
	require.False(t, stopped.State.CanSend())
	require.True(t, stopped.missingContinuation())
}

// TestSettlementBeforeEvidenceWake keeps a resumable handle when tool evidence precedes its notification.
func TestSettlementBeforeEvidenceWake(t *testing.T) {
	t.Parallel()

	// Arrange a committed tool effect while the input is still dispatching.
	r := begin(ManagedRecord{}, chat.Message{}, false)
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

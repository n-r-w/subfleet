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

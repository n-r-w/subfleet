//go:build !integration

package transport

import (
	"context"
	"io"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestSubscriptionReceiveBatchesAdmissionEventsAndClosure verifies transport-native batching semantics.
func TestSubscriptionReceiveBatchesAdmissionEventsAndClosure(t *testing.T) {
	t.Parallel()
	// Arrange a subscription queue with admission, buffered events plus trailing error, and closure.
	_, cancel := context.WithCancel(t.Context())
	sub := &Subscription{
		cancel: cancel,
		queue:  make(chan delivery, replayBatch),
	}
	t.Cleanup(sub.Close)

	// Act on quiet-journal admission delivery.
	sub.queue <- delivery{}
	admitted := sub.Receive()

	// Assert admission is signaled without events or error.
	require.Same(t, sub, admitted.Stream)
	require.True(t, admitted.Admitted)
	require.Empty(t, admitted.Events)
	require.NoError(t, admitted.Err)
	require.False(t, admitted.Closed)

	// Act on buffered event followed immediately by a trailing read failure.
	var ev operator.HistoryEvent
	ev.Seq = 7
	sub.queue <- delivery{
		event: mo.Some(ev),
		err:   nil,
	}
	sub.queue <- delivery{
		event: mo.None[operator.HistoryEvent](),
		err:   io.ErrUnexpectedEOF,
	}
	batch := sub.Receive()

	// Assert both the committed event and trailing error arrive in one batch.
	require.Same(t, sub, batch.Stream)
	require.False(t, batch.Admitted)
	require.Len(t, batch.Events, 1)
	require.Equal(t, int64(7), batch.Events[0].Seq)
	require.ErrorIs(t, batch.Err, io.ErrUnexpectedEOF)
	require.False(t, batch.Closed)

	// Act on a closed channel.
	close(sub.queue)
	closed := sub.Receive()

	// Assert closure yields io.EOF with Closed set.
	require.Same(t, sub, closed.Stream)
	require.ErrorIs(t, closed.Err, io.EOF)
	require.True(t, closed.Closed)
}

//go:build !integration

package session

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

// TestHistoryWakeupsCoalesceIndependently verifies neither slow readers nor unrelated sessions block the publisher.
func TestHistoryWakeupsCoalesceIndependently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two readers for one session and a reader for a different session.
		service := New(nil, nil, nil, nil)
		first, closeFirst := service.SubscribeHistory("sf-1")
		second, closeSecond := service.SubscribeHistory("sf-1")
		unrelated, closeUnrelated := service.SubscribeHistory("sf-2")
		defer closeSecond()
		defer closeUnrelated()

		// Act by publishing many commits without reading from any subscriber.
		for range 100 {
			service.notify("sf-1")
		}

		// Assert each relevant subscriber has one wakeup and explicit release prevents future delivery.
		require.Len(t, first, 1)
		require.Len(t, second, 1)
		require.Empty(t, unrelated)
		<-first
		closeFirst()
		service.notify("sf-1")
		require.Empty(t, first)
		require.Len(t, second, 1)
	})
}

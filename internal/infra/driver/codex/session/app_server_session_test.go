//go:build !integration

package session

import (
	"context"
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
)

// TestDispatchRateLimitsNotification verifies OnRateLimits routing and nil-safety in Transport.Dispatch.
func TestDispatchRateLimitsNotification(t *testing.T) {
	t.Parallel()

	// Arrange a rate-limits notification envelope and a transport with OnRateLimits configured.
	payload := jsontext.Value(`{"rateLimits":{"limitId":"codex"}}`)
	frame := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  framing.RateLimitsUpdated,
		Params:  payload,
		Result:  nil,
		Error:   nil,
	}
	var got jsontext.Value
	fallbackCalled := false
	transport := Transport{
		Process:       nil,
		Frames:        nil,
		ReadScanErr:   nil,
		AnswerRequest: nil,
		OnLoss:        nil,
		OnUsage:       nil,
		OnRateLimits: func(_ context.Context, raw jsontext.Value) {
			got = raw
		},
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}

	// Act by dispatching the notification with OnRateLimits attached.
	err := transport.Dispatch(t.Context(), frame, func(framing.Envelope) error {
		fallbackCalled = true
		return nil
	})

	// Assert OnRateLimits received the raw payload instead of the generic observer.
	require.NoError(t, err)
	require.Equal(t, payload, got)
	require.False(t, fallbackCalled)

	// Arrange the same transport without OnRateLimits.
	transport.OnRateLimits = nil

	// Act by dispatching the notification when OnRateLimits is nil.
	err = transport.Dispatch(t.Context(), frame, func(framing.Envelope) error {
		fallbackCalled = true
		return nil
	})

	// Assert Dispatch stays nil-safe and delegates to the generic observer.
	require.NoError(t, err)
	require.True(t, fallbackCalled)
}

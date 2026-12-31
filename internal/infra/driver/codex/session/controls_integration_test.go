//go:build integration

package session

import (
	"encoding/json/jsontext"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
)

// TestModelImageSupport verifies that advertised image modality enables images without publishing count ceilings.
func TestModelImageSupport(t *testing.T) {
	t.Parallel()

	// Arrange a small model discovery exchange on the Codex RPC transport.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	frames := make(chan framing.Envelope, 1)
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Error:   nil,
		Result: jsontext.Value(`{"data":[{"model":"vision","inputModalities":["text","image"]},` +
			`{"model":"text-only","inputModalities":["text"]}]}`),
	}
	transport := Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:              frames,
		ReadScanErr:         nil,
		AnswerRequest:       nil,
		OnLoss:              nil,
		OnUsage:             nil,
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}

	// Act by discovering image support from the native catalog.
	_, limits, err := transport.models(t.Context(), "")
	require.NoError(t, err)

	// Assert vision support is independent of count limits and absent for the text-only model.
	vision := limits["vision"]
	require.True(t, vision.Supported)
	require.True(t, vision.MaxPerMessage.IsNone())
	require.True(t, vision.MaxPerRequest.IsNone())
	require.False(t, limits["text-only"].Supported)
}

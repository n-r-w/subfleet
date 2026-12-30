//go:build integration

package session

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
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
		Version: framing.RPCVersion, ID: jsontext.Value("1"), Method: "", Params: nil, Error: nil,
		Result: jsontext.Value(`{"data":[{"model":"vision","inputModalities":["text","image"]},` +
			`{"model":"text-only","inputModalities":["text"]}]}`),
	}
	transport := Transport{
		Process: &proc.Process{Input: w, Output: nil, LaunchedAt: time.Time{}}, Frames: frames,
		ReadScanErr: nil, AnswerRequest: nil, OnLoss: nil, OnUsage: nil, pendingUsage: nil,
		nextID: 0, controls: sessionControls{}, toolPolicies: nil,
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan uc.DriverEvent)
	published := make(chan uc.DriverEvent, 1)
	go func() {
		select {
		case event := <-events:
			published <- event
			if event.Ack != nil {
				event.Ack <- nil
			}
		case <-ctx.Done():
		}
	}()

	// Act by discovering and publishing session capabilities from the native catalog.
	require.NoError(
		t,
		transport.discover(ctx, "thread", jsontext.Value(`{"model":"vision"}`), 1, events, launch.Plan{}),
	)

	// Assert vision support is independent of count limits and absent for the text-only model.
	event := <-published
	require.Equal(t, uc.CapabilitiesChanged, event.Kind)
	limits := event.Capabilities.Images
	vision := limits["vision"]
	require.True(t, vision.Supported)
	require.True(t, vision.MaxPerMessage.IsNone())
	require.True(t, vision.MaxPerRequest.IsNone())
	require.False(t, limits["text-only"].Supported)
}

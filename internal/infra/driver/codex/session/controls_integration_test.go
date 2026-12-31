//go:build integration

package session

import (
	"context"
	"encoding/json/jsontext"
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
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

// TestWriteFrameBrokenPipeDrainsUsageViaDispatch verifies buffered usage notifications dispatch during EPIPE drain.
func TestWriteFrameBrokenPipeDrainsUsageViaDispatch(t *testing.T) {
	t.Parallel()

	// Arrange a broken command pipe with buffered usage, server-request, and ordinary frames before EOF.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, r.Close())
	t.Cleanup(func() { _ = w.Close() })

	frames := make(chan framing.Envelope, 3)
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  usageUpdated,
		Params: jsontext.Value(
			`{"threadId":"thr-epipe","tokenUsage":{"last":{"totalTokens":4200},` +
				`"total":{"totalTokens":9100,"inputTokens":7000,"outputTokens":2100,"cachedInputTokens":3000},` +
				`"modelContextWindow":128000}}`,
		),
		Result: nil,
		Error:  nil,
	}
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("77"),
		Method:  "item/commandExecution/requestApproval",
		Params:  jsontext.Value(`{}`),
		Result:  nil,
		Error:   nil,
	}
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  framing.AgentDelta,
		Params:  jsontext.Value(`{"threadId":"thr-epipe","delta":"final"}`),
		Result:  nil,
		Error:   nil,
	}
	close(frames)

	var emitted []uc.DriverEvent
	var observed []framing.Envelope
	answered := false
	transport := Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:      frames,
		ReadScanErr: func() error { return io.EOF },
		AnswerRequest: func(string) map[string]any {
			answered = true
			return map[string]any{}
		},
		OnLoss: nil,
		OnUsage: func(_ context.Context, ev uc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}
	require.NoError(t, transport.BindUsage(t.Context(), "thr-epipe", 15))

	// Act by writing a frame to the broken pipe so writeFrame enters the EPIPE drain loop.
	writeErr := transport.writeFrame(
		t.Context(),
		"turn/interrupt",
		map[string]any{"method": "turn/interrupt"},
		func(f framing.Envelope) error {
			observed = append(observed, f)
			return nil
		},
	)

	// Assert the original EPIPE write error is retained, usage dispatched via OnUsage,
	// server requests were skipped, and ordinary notifications reached observe.
	require.ErrorIs(t, writeErr, syscall.EPIPE)
	require.False(t, answered)
	require.Len(t, observed, 1)
	require.Equal(t, framing.AgentDelta, observed[0].Method)
	require.Len(t, emitted, 2)
	require.Equal(t, uc.ContextUsageUpdated, emitted[0].Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(4200)),
		LimitTokens: 128000,
	}), emitted[0].ContextUsage)
	require.Equal(t, uc.SessionUsageUpdated, emitted[1].Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(9100)),
		InputTokens:       mo.Some(int64(7000)),
		OutputTokens:      mo.Some(int64(2100)),
		CachedInputTokens: mo.Some(int64(3000)),
		Cost:              mo.None[execution.SessionCost](),
	}), emitted[1].SessionUsage)
}

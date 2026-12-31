//go:build !integration

package submission

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestModelTelemetry keeps optional capacity independent of model discovery.
func TestModelTelemetry(t *testing.T) {
	t.Parallel()
	// Arrange an inventory with an unusable token capacity.
	const raw = `{"models":[{"provider":"custom","id":"other","contextWindow":128000.5}]}`
	var registry nativeRegistry
	// Act through Pi's catalog decoder.
	err := json.Unmarshal([]byte(raw), &registry)
	// Assert the model remains selectable.
	require.NoError(t, err)
	require.Equal(t, "other", registry.Models[0].ID)
}

// TestSessionUsage distinguishes absent telemetry, explicit invalidation, and a known empty window.
func TestSessionUsage(t *testing.T) {
	t.Parallel()
	// Act and assert each stats response has a distinct effect.
	_, reported := sessionUsage(nil, 100)
	require.False(t, reported)
	cleared, reported := sessionUsage(jsontext.Value("null"), 100)
	require.True(t, reported)
	require.True(t, cleared.IsNone())
	empty, reported := sessionUsage(jsontext.Value("0"), 100)
	require.True(t, reported)
	require.Equal(t, mo.Some(int64(0)), empty.MustGet().UsedTokens)
}

// TestAssistantUsage includes cached tokens only when the total needs reconstruction.
func TestAssistantUsage(t *testing.T) {
	t.Parallel()
	// Arrange complete, partial, and unrelated native messages.
	const complete = `{"role":"assistant","usage":{"input":1,"output":2,"cacheRead":3,"cacheWrite":4}}`
	const zeroTotal = `{"role":"assistant","usage":{"totalTokens":0,"input":1,"output":2,"cacheRead":3,"cacheWrite":4}}`
	const aborted = `{"role":"assistant","stopReason":"aborted","usage":{"totalTokens":100}}`
	const failed = `{"role":"assistant","stopReason":"error","usage":{"totalTokens":100}}`
	const partial = `{"role":"assistant","usage":{"input":1}}`
	const tool = `{"role":"toolResult","usage":{"totalTokens":99}}`
	// Act and assert only the complete assistant message supplies an estimate.
	require.Equal(t, mo.Some(int64(10)), assistantUsage(jsontext.Value(complete), 100).MustGet().UsedTokens)
	require.True(t, assistantUsage(jsontext.Value(partial), 100).IsNone())
	require.True(t, assistantUsage(jsontext.Value(tool), 100).IsNone())
	require.True(t, assistantUsage(jsontext.Value(aborted), 100).IsNone())
	require.True(t, assistantUsage(jsontext.Value(failed), 100).IsNone())
	require.Equal(t, mo.Some(int64(10)), assistantUsage(jsontext.Value(zeroTotal), 100).MustGet().UsedTokens)
}

// TestDelegatedStreamMessageEndAndCompactionUsage verifies delegated message_end usage emission and compaction clear.
func TestDelegatedStreamMessageEndAndCompactionUsage(t *testing.T) {
	t.Parallel()
	// Arrange a delegated stream and transport with a cached model window.
	events := make(chan uc.DriverEvent, 8)
	transport := NewTransport(nil, nil, 5, events)
	transport.window.Store(32000)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe: func(framing.Envelope, bool) ([]execution.Progress, int64) {
			return []execution.Progress{{
				Kind:       execution.Text,
				Text:       "answer",
				Tool:       "",
				ToolServer: "",
				ToolOutput: "",
				ToolID:     "",
				Subject:    "",
				Args:       nil,
				Background: false,
				Failed:     false,
			}}, 0
		},
		Settle: nil,
	})
	stream.active = true
	msgRecord := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{"totalTokens":14500}}}`,
	)

	// Act by observing a delegated assistant message_end record.
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, msgRecord))

	// Assert both the progress output and the derived context usage snapshot are emitted in order.
	require.Len(t, events, 2)
	outEv := <-events
	require.Equal(t, uc.Output, outEv.Kind)
	usageEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, usageEv.Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(14500)),
		LimitTokens: 32000,
	}), usageEv.ContextUsage)

	// Act on an aborted compaction_end, then a committed compaction_end outside any turn.
	stream.active = false
	abortedCompaction := steerRecord(t, `{"type":"compaction_end","aborted":true,"result":{"summary":"ok"}}`)
	committedCompaction := steerRecord(t, `{"type":"compaction_end","aborted":false,"result":{"summary":"ok"}}`)
	require.NoError(t, stream.observeNotification(t.Context(), transport, abortedCompaction, nil, nil))
	require.Empty(t, events)
	require.NoError(t, stream.observeNotification(t.Context(), transport, committedCompaction, nil, nil))

	// Assert only committed non-aborted compaction emits an explicit usage clear for delegated sessions.
	require.Len(t, events, 1)
	clearEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, clearEv.Kind)
	require.True(t, clearEv.ContextUsage.IsNone())
}

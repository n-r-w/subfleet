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

	// Assert progress output, context usage, and cumulative session usage are emitted in order.
	require.Len(t, events, 3)
	outEv := <-events
	require.Equal(t, uc.Output, outEv.Kind)
	usageEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, usageEv.Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(14500)),
		LimitTokens: 32000,
	}), usageEv.ContextUsage)
	sessionEv := <-events
	require.Equal(t, uc.SessionUsageUpdated, sessionEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(14500)),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.None[execution.SessionCost](),
	}), sessionEv.SessionUsage)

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

// TestPiSessionUsageNormalizationAccumulationAndManagedStream checks Pi normalization, cost gating, and live deltas.
func TestPiSessionUsageNormalizationAccumulationAndManagedStream(t *testing.T) {
	t.Parallel()
	// Arrange a managed stream and transport with a cached model window.
	events := make(chan uc.DriverEvent, 16)
	transport := NewTransport(nil, nil, 8, events)
	transport.window.Store(64000)
	transport.managed = &managedSession{}
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe:     func(framing.Envelope, bool) ([]execution.Progress, int64) { return nil, 0 },
		Settle:      nil,
	})
	stream.active = true

	// Act with a priced assistant message where totalTokens is 0 and input excludes cacheRead/cacheWrite.
	priced := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{`+
			`"input":100,"output":20,"cacheRead":40,"cacheWrite":10,"totalTokens":0,"cost":{"total":0.035}}}}`,
	)
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, priced))

	// Assert InputTokens includes input+cacheRead+cacheWrite, TotalTokens uses component sum, and positive USD cost emits.
	require.Len(t, events, 2)
	ctx1 := <-events
	require.Equal(t, uc.ContextUsageUpdated, ctx1.Kind)
	require.Equal(t, mo.Some(int64(170)), ctx1.ContextUsage.MustGet().UsedTokens)
	sum1 := <-events
	require.Equal(t, uc.SessionUsageUpdated, sum1.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(170)),
		InputTokens:       mo.Some(int64(150)),
		OutputTokens:      mo.Some(int64(20)),
		CachedInputTokens: mo.Some(int64(40)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.035,
			Currency: "USD",
		}),
	}), sum1.SessionUsage)

	// Act with an unpriced assistant message (cost == 0), a zero-usage message, and a toolResult.
	unpriced := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{`+
			`"input":200,"output":50,"cacheRead":100,"cacheWrite":0,"totalTokens":350,"cost":{"total":0}}}}`,
	)
	allZero := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"aborted","usage":{`+
			`"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"total":0}}}}`,
	)
	toolRes := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"toolResult","usage":{"totalTokens":999,"cost":{"total":1}}}}`,
	)
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, unpriced))
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, allZero))
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, toolRes))

	// Assert deltas accumulate while keeping prior positive cost, and zero/toolResult messages emit nothing.
	require.Len(t, events, 2)
	<-events // ContextUsageUpdated for second message
	sum2 := <-events
	require.Equal(t, uc.SessionUsageUpdated, sum2.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(520)),
		InputTokens:       mo.Some(int64(450)),
		OutputTokens:      mo.Some(int64(70)),
		CachedInputTokens: mo.Some(int64(140)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.035,
			Currency: "USD",
		}),
	}), sum2.SessionUsage)

	// Assert unpriced-only normalization omits Cost when cost == 0 and rejects negative token counts.
	onlyUnpriced, ok := normalizePiSessionUsage(
		mo.Some(int64(50)),
		mo.Some(int64(10)),
		mo.Some(int64(20)),
		mo.Some(int64(5)),
		mo.Some(int64(85)),
		mo.Some(0.0),
	)
	require.True(t, ok)
	require.True(t, onlyUnpriced.Cost.IsNone())
	require.Equal(t, mo.Some(int64(75)), onlyUnpriced.InputTokens)
	_, ok = normalizePiSessionUsage(
		mo.Some(int64(-1)), mo.None[int64](), mo.None[int64](), mo.None[int64](), mo.None[int64](), mo.None[float64](),
	)
	require.False(t, ok)
}

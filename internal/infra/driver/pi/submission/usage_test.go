//go:build !integration

package submission

import (
	"context"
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
	// Act and assert only the complete assistant message supplies a context footprint.
	ctxOf := func(raw string) mo.Option[execution.ContextUsage] {
		ctxUsage, _ := decodeMessageUsage(jsontext.Value(raw), 100)
		return ctxUsage
	}
	require.Equal(t, mo.Some(int64(10)), ctxOf(complete).MustGet().UsedTokens)
	require.True(t, ctxOf(partial).IsNone())
	require.True(t, ctxOf(tool).IsNone())
	require.True(t, ctxOf(aborted).IsNone())
	require.True(t, ctxOf(failed).IsNone())
	require.Equal(t, mo.Some(int64(10)), ctxOf(zeroTotal).MustGet().UsedTokens)
}

// TestDelegatedStreamMessageEndAndCompactionUsage verifies delegated message_end usage emission and compaction clear.
func TestDelegatedStreamMessageEndAndCompactionUsage(t *testing.T) {
	t.Parallel()
	// Arrange a delegated stream and transport with a cached model window.
	events := make(chan uc.DriverEvent, 8)
	transport := NewTransport(nil, nil, 5, false, events)
	transport.window.Store(32000)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe: func(framing.Envelope, bool) ([]execution.Progress, int64) {
			return []execution.Progress{{
				NestedTools: nil,
				Kind:        execution.Text,
				Text:        "answer",
				Tool:        "",
				ToolServer:  "",
				ToolOutput:  "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Background:  false,
				Failed:      false,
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
	transport := NewTransport(nil, nil, 8, false, events)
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

	// Act with an unpriced assistant message (cost == 0), a zero-usage aborted message, and a priced toolResult.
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
		`{"type":"message_end","message":{"role":"toolResult","usage":{`+
			`"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"totalTokens":15,"cost":{"total":0.015}}}}`,
	)
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, unpriced))
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, allZero))
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, toolRes))

	// Assert assistant deltas emit context + cumulative usage, zero-usage emits nothing,
	// and priced toolResult emits cumulative usage without touching context footprint.
	require.Len(t, events, 3)
	<-events // ContextUsageUpdated for second assistant message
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
	toolSum := <-events
	require.Equal(t, uc.SessionUsageUpdated, toolSum.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(535)),
		InputTokens:       mo.Some(int64(460)),
		OutputTokens:      mo.Some(int64(75)),
		CachedInputTokens: mo.Some(int64(140)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.05,
			Currency: "USD",
		}),
	}), toolSum.SessionUsage)

	// Assert unpriced-only normalization omits Cost when cost == 0, omits InputTokens when input is absent,
	// and rejects negative token counts.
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
	cacheReadOnly, ok := normalizePiSessionUsage(
		mo.None[int64](),
		mo.None[int64](),
		mo.Some(int64(40)),
		mo.None[int64](),
		mo.Some(int64(0)),
		mo.None[float64](),
	)
	require.True(t, ok)
	require.True(t, cacheReadOnly.InputTokens.IsNone())
	require.Equal(t, mo.Some(int64(40)), cacheReadOnly.CachedInputTokens)
	require.Equal(t, mo.Some(int64(0)), cacheReadOnly.TotalTokens)
	_, ok = normalizePiSessionUsage(
		mo.Some(int64(-1)), mo.None[int64](), mo.None[int64](), mo.None[int64](), mo.None[int64](), mo.None[float64](),
	)
	require.False(t, ok)
}

// TestPiStreamNonAssistantUsageAndAuthoritativeReplacement checks compaction, entries, and stats reconciliation.
func TestPiStreamNonAssistantUsageAndAuthoritativeReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a fresh delegated stream and transport with a cached window.
	events := make(chan uc.DriverEvent, 16)
	transport := NewTransport(nil, nil, 6, false, events)
	transport.window.Store(64000)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe:     func(framing.Envelope, bool) ([]execution.Progress, int64) { return nil, 0 },
		Settle:      nil,
	})
	noopObserve := func(context.Context, *Stream, framing.Envelope) error { return nil }

	// Act with an aborted compaction_end with usage, then a committed compaction_end with positive usage.
	abortedCompact := steerRecord(
		t,
		`{"type":"compaction_end","aborted":true,"result":{"summary":"ignored",`+
			`"usage":{"input":100,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":120,"cost":{"total":0.01}}}}`,
	)
	committedCompact := steerRecord(
		t,
		`{"type":"compaction_end","aborted":false,"result":{"summary":"ok",`+
			`"usage":{"input":100,"output":20,"cacheRead":30,"cacheWrite":10,"totalTokens":160,"cost":{"total":0.02}}}}`,
	)
	require.NoError(t, stream.observeNotification(t.Context(), transport, abortedCompact, nil, noopObserve))
	require.Empty(t, events)
	require.NoError(t, stream.observeNotification(t.Context(), transport, committedCompact, nil, noopObserve))

	// Assert committed compaction emits ContextUsageUpdated(None) AND cumulative SessionUsageUpdated.
	require.Len(t, events, 2)
	clearEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, clearEv.Kind)
	require.True(t, clearEv.ContextUsage.IsNone())
	compactUsageEv := <-events
	require.Equal(t, uc.SessionUsageUpdated, compactUsageEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(160)),
		InputTokens:       mo.Some(int64(140)),
		OutputTokens:      mo.Some(int64(20)),
		CachedInputTokens: mo.Some(int64(30)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.02,
			Currency: "USD",
		}),
	}), compactUsageEv.SessionUsage)

	// Act with entry_appended records for usage, branch_summary, compaction, and an ignored custom_message.
	usageEntry := steerRecord(
		t,
		`{"type":"entry_appended","entry":{"type":"usage","usage":{`+
			`"input":50,"output":10,"cacheRead":10,"cacheWrite":0,"totalTokens":70,"cost":{"total":0.005}}}}`,
	)
	branchEntry := steerRecord(
		t,
		`{"type":"entry_appended","entry":{"type":"branch_summary","usage":{`+
			`"input":40,"output":10,"cacheRead":0,"cacheWrite":0,"totalTokens":50,"cost":{"total":0.005}}}}`,
	)
	compactionEntry := steerRecord(
		t,
		`{"type":"entry_appended","entry":{"type":"compaction","usage":{`+
			`"input":20,"output":5,"cacheRead":5,"cacheWrite":0,"totalTokens":30,"cost":{"total":0.01}}}}`,
	)
	customEntry := steerRecord(
		t,
		`{"type":"entry_appended","entry":{"type":"custom_message","usage":{"totalTokens":999,"cost":{"total":5}}}}`,
	)
	require.NoError(t, stream.observeNotification(t.Context(), transport, usageEntry, nil, noopObserve))
	require.NoError(t, stream.observeNotification(t.Context(), transport, branchEntry, nil, noopObserve))
	require.NoError(t, stream.observeNotification(t.Context(), transport, compactionEntry, nil, noopObserve))
	require.NoError(t, stream.observeNotification(t.Context(), transport, customEntry, nil, noopObserve))

	// Assert all three billable entry types accumulated and custom_message was ignored.
	require.Len(t, events, 3)
	<-events
	<-events
	entrySumEv := <-events
	require.Equal(t, uc.SessionUsageUpdated, entrySumEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(310)),
		InputTokens:       mo.Some(int64(265)),
		OutputTokens:      mo.Some(int64(45)),
		CachedInputTokens: mo.Some(int64(45)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.04,
			Currency: "USD",
		}),
	}), entrySumEv.SessionUsage)

	// Act by applying authoritative stats replacement with the same totals, then another assistant message.
	transport.replaceTotals(entrySumEv.SessionUsage.MustGet())
	stream.active = true
	nextAssistant := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{`+
			`"input":10,"output":5,"cacheRead":5,"cacheWrite":0,"totalTokens":20,"cost":{"total":0.01}}}}`,
	)
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, nextAssistant))

	// Assert totals increment cleanly once on top of the authoritative snapshot.
	require.Len(t, events, 2)
	<-events // ContextUsageUpdated
	afterStatsEv := <-events
	require.Equal(t, uc.SessionUsageUpdated, afterStatsEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(330)),
		InputTokens:       mo.Some(int64(280)),
		OutputTokens:      mo.Some(int64(50)),
		CachedInputTokens: mo.Some(int64(50)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.05,
			Currency: "USD",
		}),
	}), afterStatsEv.SessionUsage)
}

// TestPiResumedTransportWithholdsDeltasUntilBaseline verifies resumed handles never overwrite saved totals from zero.
func TestPiResumedTransportWithholdsDeltasUntilBaseline(t *testing.T) {
	t.Parallel()
	// Arrange a resumed transport whose authoritative stats baseline has not succeeded yet.
	events := make(chan uc.DriverEvent, 8)
	transport := NewTransport(nil, nil, 9, true, events)
	transport.window.Store(64000)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe:     func(framing.Envelope, bool) ([]execution.Progress, int64) { return nil, 0 },
		Settle:      nil,
	})
	stream.active = true
	noopObserve := func(context.Context, *Stream, framing.Envelope) error { return nil }

	// Act with a priced assistant message, a priced toolResult, a compaction_end with usage, and an entry_appended usage.
	assistantMsg := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{`+
			`"input":1000,"output":200,"cacheRead":0,"cacheWrite":0,"totalTokens":1200,"cost":{"total":0.02}}}}`,
	)
	toolMsg := steerRecord(
		t,
		`{"type":"message_end","message":{"role":"toolResult","usage":{`+
			`"input":100,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":120,"cost":{"total":0.005}}}}`,
	)
	compactMsg := steerRecord(
		t,
		`{"type":"compaction_end","aborted":false,"result":{"summary":"ok",`+
			`"usage":{"input":50,"output":10,"cacheRead":0,"cacheWrite":0,"totalTokens":60,"cost":{"total":0.002}}}}`,
	)
	entryMsg := steerRecord(
		t,
		`{"type":"entry_appended","entry":{"type":"usage","usage":{`+
			`"input":30,"output":5,"cacheRead":0,"cacheWrite":0,"totalTokens":35,"cost":{"total":0.001}}}}`,
	)
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, assistantMsg))
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, toolMsg))
	require.NoError(t, stream.observeNotification(t.Context(), transport, compactMsg, nil, noopObserve))
	require.NoError(t, stream.observeNotification(t.Context(), transport, entryMsg, nil, noopObserve))

	// Assert live context updates (and compaction clear) still emit, while every cumulative delta is withheld.
	require.Len(t, events, 2)
	ctxEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, ctxEv.Kind)
	require.Equal(t, mo.Some(int64(1200)), ctxEv.ContextUsage.MustGet().UsedTokens)
	clearEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, clearEv.Kind)
	require.True(t, clearEv.ContextUsage.IsNone())

	// Act by establishing the authoritative baseline and receiving a subsequent assistant message.
	transport.replaceTotals(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(80000)),
		InputTokens:       mo.Some(int64(60000)),
		OutputTokens:      mo.Some(int64(20000)),
		CachedInputTokens: mo.Some(int64(10000)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   1.5,
			Currency: "USD",
		}),
	})
	require.NoError(t, stream.ObserveRecord(t.Context(), transport, assistantMsg))

	// Assert the post-recovery delta increments cleanly once from the established baseline.
	require.Len(t, events, 2)
	<-events // ContextUsageUpdated
	recoveredEv := <-events
	require.Equal(t, uc.SessionUsageUpdated, recoveredEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(81200)),
		InputTokens:       mo.Some(int64(61000)),
		OutputTokens:      mo.Some(int64(20200)),
		CachedInputTokens: mo.Some(int64(10000)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   1.52,
			Currency: "USD",
		}),
	}), recoveredEv.SessionUsage)
}

//go:build !integration

package session

import (
	"context"
	"encoding/json/jsontext"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestDelegatedCodexBindUsageAndFiltering verifies pre-bind buffering and live thread-scoped usage.
func TestDelegatedCodexBindUsageAndFiltering(t *testing.T) {
	t.Parallel()
	// Arrange a delegated Codex transport (no managed sessionControls) with OnUsage capturing emitted events.
	var emitted []uc.DriverEvent
	transport := Transport{
		Process:       nil,
		Frames:        nil,
		ReadScanErr:   nil,
		AnswerRequest: nil,
		OnLoss:        nil,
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
	notice := func(raw string) framing.Envelope {
		return framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  usageUpdated,
			Params:  jsontext.Value(raw),
			Result:  nil,
			Error:   nil,
		}
	}
	unexpected := func(framing.Envelope) error {
		t.Fatal("usage notification must not fall through to generic observer")
		return nil
	}

	// Act by delivering pre-bind usage for two threads plus a malformed payload.
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(`{"threadId":"other","tokenUsage":{"last":{"totalTokens":50},`+
			`"total":{"totalTokens":500,"inputTokens":400,"outputTokens":100,"cachedInputTokens":200},`+
			`"modelContextWindow":1000}}`),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(`{"threadId":"thr-1","tokenUsage":{"last":{"totalTokens":123},`+
			`"total":{"totalTokens":999,"inputTokens":800,"outputTokens":199,"cachedInputTokens":400},`+
			`"modelContextWindow":1000}}`),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(t.Context(), notice(`{not-json`), unexpected))

	// Assert no event emitted before BindUsage, and BindUsage flushes both context and cumulative snapshots for thr-1.
	require.Empty(t, emitted)
	require.NoError(t, transport.BindUsage(t.Context(), "thr-1", 11))
	require.Len(t, emitted, 2)
	require.Equal(t, uc.ContextUsageUpdated, emitted[0].Kind)
	require.Equal(t, uint64(11), emitted[0].HandleEpoch)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(123)),
		LimitTokens: 1000,
	}), emitted[0].ContextUsage)
	require.Equal(t, uc.SessionUsageUpdated, emitted[1].Kind)
	require.Equal(t, uint64(11), emitted[1].HandleEpoch)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(999)),
		InputTokens:       mo.Some(int64(800)),
		OutputTokens:      mo.Some(int64(199)),
		CachedInputTokens: mo.Some(int64(400)),
		Cost:              mo.None[execution.SessionCost](),
	}), emitted[1].SessionUsage)
	// Assert BindUsage cleared both pre-bind buffers, discarding foreign thread snapshots.
	require.Nil(t, transport.pendingUsage)
	require.Nil(t, transport.pendingSessionUsage)

	// Act with a foreign-thread update, a zero-context update, and a total-only update with null window.
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(
			`{"threadId":"other","tokenUsage":{"last":{"totalTokens":999},`+
				`"total":{"totalTokens":999},"modelContextWindow":1000}}`,
		),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(
			`{"threadId":"thr-1","tokenUsage":{"last":{"totalTokens":0},`+
				`"total":{"totalTokens":1200,"inputTokens":900,"outputTokens":300,"cachedInputTokens":500},`+
				`"modelContextWindow":2000}}`,
		),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(
			`{"threadId":"thr-1","tokenUsage":{"last":{"totalTokens":50},`+
				`"total":{"totalTokens":1500,"inputTokens":1100,"outputTokens":400,"cachedInputTokens":600},`+
				`"modelContextWindow":null}}`,
		),
		unexpected,
	))

	// Assert thr-1 emits live context and cumulative snapshots independently, including when modelContextWindow is null.
	require.Len(t, emitted, 5)
	require.Equal(t, uc.ContextUsageUpdated, emitted[2].Kind)
	require.Equal(t, uint64(11), emitted[2].HandleEpoch)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 2000,
	}), emitted[2].ContextUsage)
	require.Equal(t, uc.SessionUsageUpdated, emitted[3].Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1200)),
		InputTokens:       mo.Some(int64(900)),
		OutputTokens:      mo.Some(int64(300)),
		CachedInputTokens: mo.Some(int64(500)),
		Cost:              mo.None[execution.SessionCost](),
	}), emitted[3].SessionUsage)
	require.Equal(t, uc.SessionUsageUpdated, emitted[4].Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1500)),
		InputTokens:       mo.Some(int64(1100)),
		OutputTokens:      mo.Some(int64(400)),
		CachedInputTokens: mo.Some(int64(600)),
		Cost:              mo.None[execution.SessionCost](),
	}), emitted[4].SessionUsage)
}

// TestCodexOverflowSentinelIgnored verifies Codex context-overflow sentinels do not overwrite reliable metrics.
func TestCodexOverflowSentinelIgnored(t *testing.T) {
	t.Parallel()

	// Arrange a helper producing thread/tokenUsage/updated notifications on a Codex transport.
	notice := func(raw string) framing.Envelope {
		return framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  usageUpdated,
			Params:  jsontext.Value(raw),
			Result:  nil,
			Error:   nil,
		}
	}
	unexpected := func(framing.Envelope) error {
		t.Fatal("usage notification must not fall through to generic observer")
		return nil
	}
	newTransport := func() (*Transport, *[]uc.DriverEvent) {
		var emitted []uc.DriverEvent
		return &Transport{
			Process:       nil,
			Frames:        nil,
			ReadScanErr:   nil,
			AnswerRequest: nil,
			OnLoss:        nil,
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
		}, &emitted
	}
	const overflowSentinel = `{"threadId":"thr-1","tokenUsage":{` +
		`"last":{"totalTokens":0,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
		`"total":{"totalTokens":128000,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
		`"modelContextWindow":128000}}`

	t.Run(
		"ignores pre-bind and post-reading overflow above and below limit then accepts normal reports",
		func(t *testing.T) {
			t.Parallel()
			// Arrange an unbound transport that receives an overflow sentinel before binding.
			transport, emitted := newTransport()

			// Act by dispatching a pre-bind overflow sentinel and then binding the thread.
			require.NoError(t, transport.Dispatch(t.Context(), notice(overflowSentinel), unexpected))
			require.NoError(t, transport.BindUsage(t.Context(), "thr-1", 4))

			// Assert the pre-bind sentinel was neither buffered nor emitted.
			require.Empty(t, *emitted)

			// Act with a reading above the window limit, an overflow sentinel, a reading below the limit,
			// another overflow sentinel, and a subsequent normal reading.
			const aboveLimit = `{"threadId":"thr-1","tokenUsage":{` +
				`"last":{"totalTokens":120000,"inputTokens":110000,"cachedInputTokens":50000,` +
				`"outputTokens":10000,"reasoningOutputTokens":2000},` +
				`"total":{"totalTokens":300000,"inputTokens":260000,"cachedInputTokens":120000,` +
				`"outputTokens":40000,"reasoningOutputTokens":5000},` +
				`"modelContextWindow":128000}}`
			const belowLimit = `{"threadId":"thr-1","tokenUsage":{` +
				`"last":{"totalTokens":20000,"inputTokens":18000,"cachedInputTokens":6000,` +
				`"outputTokens":2000,"reasoningOutputTokens":0},` +
				`"total":{"totalTokens":50000,"inputTokens":45000,"cachedInputTokens":15000,` +
				`"outputTokens":5000,"reasoningOutputTokens":0},` +
				`"modelContextWindow":128000}}`
			const normalAfter = `{"threadId":"thr-1","tokenUsage":{` +
				`"last":{"totalTokens":25000,"inputTokens":22000,"cachedInputTokens":8000,` +
				`"outputTokens":3000,"reasoningOutputTokens":0},` +
				`"total":{"totalTokens":75000,"inputTokens":67000,"cachedInputTokens":23000,` +
				`"outputTokens":8000,"reasoningOutputTokens":0},` +
				`"modelContextWindow":128000}}`

			require.NoError(t, transport.Dispatch(t.Context(), notice(aboveLimit), unexpected))
			require.NoError(t, transport.Dispatch(t.Context(), notice(overflowSentinel), unexpected))
			require.NoError(t, transport.Dispatch(t.Context(), notice(belowLimit), unexpected))
			require.NoError(t, transport.Dispatch(t.Context(), notice(overflowSentinel), unexpected))
			require.NoError(t, transport.Dispatch(t.Context(), notice(normalAfter), unexpected))

			// Assert only the three real measurements emitted context and cumulative updates (6 events total).
			require.Len(t, *emitted, 6)
			require.Equal(t, mo.Some(int64(120000)), (*emitted)[0].ContextUsage.MustGet().UsedTokens)
			require.Equal(t, mo.Some(int64(300000)), (*emitted)[1].SessionUsage.MustGet().TotalTokens)
			require.Equal(t, mo.Some(int64(20000)), (*emitted)[2].ContextUsage.MustGet().UsedTokens)
			require.Equal(t, mo.Some(int64(50000)), (*emitted)[3].SessionUsage.MustGet().TotalTokens)
			require.Equal(t, mo.Some(int64(25000)), (*emitted)[4].ContextUsage.MustGet().UsedTokens)
			require.Equal(t, mo.Some(int64(75000)), (*emitted)[5].SessionUsage.MustGet().TotalTokens)
		},
	)

	t.Run("accepts valid zero context, full total with components, and null window", func(t *testing.T) {
		t.Parallel()
		// Arrange a bound transport.
		transport, emitted := newTransport()
		require.NoError(t, transport.BindUsage(t.Context(), "thr-1", 9))

		// Act with a valid zero report, a legitimate total equal to capacity with non-zero components,
		// and a total-only report with a null modelContextWindow.
		const validZero = `{"threadId":"thr-1","tokenUsage":{` +
			`"last":{"totalTokens":0,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
			`"total":{"totalTokens":0,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
			`"modelContextWindow":128000}}`
		const fullWithComponents = `{"threadId":"thr-1","tokenUsage":{` +
			`"last":{"totalTokens":0,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
			`"total":{"totalTokens":128000,"inputTokens":100000,"cachedInputTokens":40000,` +
			`"outputTokens":28000,"reasoningOutputTokens":0},` +
			`"modelContextWindow":128000}}`
		const nullWindow = `{"threadId":"thr-1","tokenUsage":{` +
			`"last":{"totalTokens":0,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
			`"total":{"totalTokens":128000,"inputTokens":0,"cachedInputTokens":0,"outputTokens":0,"reasoningOutputTokens":0},` +
			`"modelContextWindow":null}}`

		require.NoError(t, transport.Dispatch(t.Context(), notice(validZero), unexpected))
		require.NoError(t, transport.Dispatch(t.Context(), notice(fullWithComponents), unexpected))
		require.NoError(t, transport.Dispatch(t.Context(), notice(nullWindow), unexpected))

		// Assert all three contrast cases emit their expected events.
		require.Len(t, *emitted, 5)
		require.Equal(t, uc.ContextUsageUpdated, (*emitted)[0].Kind)
		require.Equal(t, mo.Some(int64(0)), (*emitted)[0].ContextUsage.MustGet().UsedTokens)
		require.Equal(t, uc.SessionUsageUpdated, (*emitted)[1].Kind)
		require.Equal(t, mo.Some(int64(0)), (*emitted)[1].SessionUsage.MustGet().TotalTokens)
		require.Equal(t, uc.ContextUsageUpdated, (*emitted)[2].Kind)
		require.Equal(t, mo.Some(int64(0)), (*emitted)[2].ContextUsage.MustGet().UsedTokens)
		require.Equal(t, uc.SessionUsageUpdated, (*emitted)[3].Kind)
		require.Equal(t, mo.Some(int64(128000)), (*emitted)[3].SessionUsage.MustGet().TotalTokens)
		require.Equal(t, mo.Some(int64(100000)), (*emitted)[3].SessionUsage.MustGet().InputTokens)
		require.Equal(t, uc.SessionUsageUpdated, (*emitted)[4].Kind)
		require.Equal(t, mo.Some(int64(128000)), (*emitted)[4].SessionUsage.MustGet().TotalTokens)
	})
}

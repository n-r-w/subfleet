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

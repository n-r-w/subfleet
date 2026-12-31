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
		OnRateLimits: nil,
		usageThread:  "",
		usageEpoch:   0,
		pendingUsage: nil,
		nextID:       0,
		controls:     sessionControls{},
		toolPolicies: nil,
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
			`"total":{"totalTokens":500},"modelContextWindow":1000}}`),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(`{"threadId":"thr-1","tokenUsage":{"last":{"totalTokens":123},`+
			`"total":{"totalTokens":999},"modelContextWindow":1000}}`),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(t.Context(), notice(`{not-json`), unexpected))

	// Assert no event emitted before BindUsage, and BindUsage flushes only thr-1 with last.totalTokens.
	require.Empty(t, emitted)
	require.NoError(t, transport.BindUsage(t.Context(), "thr-1", 11))
	require.Len(t, emitted, 1)
	require.Equal(t, uc.ContextUsageUpdated, emitted[0].Kind)
	require.Equal(t, uint64(11), emitted[0].HandleEpoch)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(123)),
		LimitTokens: 1000,
	}), emitted[0].ContextUsage)
	require.Nil(t, transport.pendingUsage)

	// Act by delivering a foreign-thread update and a valid live update after binding.
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(`{"threadId":"other","tokenUsage":{"last":{"totalTokens":999},"modelContextWindow":1000}}`),
		unexpected,
	))
	require.NoError(t, transport.Dispatch(
		t.Context(),
		notice(
			`{"threadId":"thr-1","tokenUsage":{"last":{"totalTokens":0},"total":{"totalTokens":999},"modelContextWindow":2000}}`,
		),
		unexpected,
	))

	// Assert only thr-1 emitted a live zero-token update using usageEpoch without managed controls.
	require.Len(t, emitted, 2)
	require.Equal(t, uint64(11), emitted[1].HandleEpoch)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 2000,
	}), emitted[1].ContextUsage)
}

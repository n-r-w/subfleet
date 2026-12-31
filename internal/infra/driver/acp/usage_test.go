//go:build !integration

package acp

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestDelegatedACPUsagePreBindLiveAndCoalescerPassThrough verifies delegated usage buffering and filtering.
func TestDelegatedACPUsagePreBindLiveAndCoalescerPassThrough(t *testing.T) {
	t.Parallel()
	// Arrange a delegated ACP protocol instance with buffered event channel and coalescer.
	events := make(chan executionuc.DriverEvent, 8)
	var h handle
	h.request.Epoch = 7
	h.events = events
	var p protocol
	p.handle = &h
	p.coalescer = updates.NewCoalescer(nil, nil, nil)
	p.sub.Epoch = 7
	p.sub.Coalescer = p.coalescer
	notice := func(raw string) framing.Envelope {
		return framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  framing.MethodSessionUpdate,
			Params:  jsontext.Value(raw),
			Result:  nil,
			Error:   nil,
		}
	}

	// Act by delivering pre-bind usage notifications for two candidate sessions and an invalid one.
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"other","update":{"sessionUpdate":"usage_update",`+
				`"used":100,"size":1000,"cost":{"amount":0.5,"currency":"USD"}}}`,
		),
	)
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update",`+
				`"used":12000,"size":200000,"cost":{"amount":0.14,"currency":"USD"}}}`,
		),
	)
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update",`+
				`"used":-5,"size":200000,"cost":{"amount":-1,"currency":"USD"}}}`,
		),
	)

	// Assert nothing is emitted before binding, and flushing after binding emits matching context and cost snapshots.
	require.Empty(t, events)
	p.sessionID = "sess-1"
	p.flushPendingUsage(t.Context())
	require.Len(t, events, 2)
	first := <-events
	require.Equal(t, executionuc.ContextUsageUpdated, first.Kind)
	require.Equal(t, uint64(7), first.HandleEpoch)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(12000)),
		LimitTokens: 200000,
	}), first.ContextUsage)
	firstCost := <-events
	require.Equal(t, executionuc.SessionUsageUpdated, firstCost.Kind)
	require.Equal(t, uint64(7), firstCost.HandleEpoch)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.14,
			Currency: "USD",
		}),
	}), firstCost.SessionUsage)
	// Assert pre-bind buffers are cleared after flushing the bound session.
	require.Nil(t, p.pendingUsage)
	require.Nil(t, p.pendingSessionUsage)
	require.Empty(t, events)

	// Act with bound live usage notifications: foreign session ignored, suppressUsage suppresses only context (not cost).
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"other","update":{"sessionUpdate":"usage_update",`+
				`"used":500,"size":1000,"cost":{"amount":9,"currency":"USD"}}}`,
		),
	)
	p.suppressUsage = true
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update",`+
				`"used":99000,"size":200000,"cost":{"amount":0.22,"currency":"USD"}}}`,
		),
	)
	p.suppressUsage = false
	require.Len(t, events, 1)
	suppressedCost := <-events
	require.Equal(t, executionuc.SessionUsageUpdated, suppressedCost.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.22,
			Currency: "USD",
		}),
	}), suppressedCost.SessionUsage)

	// Act with zero context, explicit zero cost, and non-USD unit (credits) without context fields.
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update",`+
				`"used":0,"size":200000,"cost":{"amount":0,"currency":"USD"}}}`,
		),
	)
	p.dispatchNotification(
		t.Context(),
		notice(
			`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","cost":{"amount":3.5,"currency":"credits"}}}`,
		),
	)
	require.Len(t, events, 3)
	second := <-events
	require.Equal(t, executionuc.ContextUsageUpdated, second.Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 200000,
	}), second.ContextUsage)
	zeroCostEv := <-events
	require.Equal(t, executionuc.SessionUsageUpdated, zeroCostEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0,
			Currency: "USD",
		}),
	}), zeroCostEv.SessionUsage)
	creditsEv := <-events
	require.Equal(t, executionuc.SessionUsageUpdated, creditsEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost: mo.Some(execution.SessionCost{
			Amount:   3.5,
			Currency: "credits",
		}),
	}), creditsEv.SessionUsage)
}

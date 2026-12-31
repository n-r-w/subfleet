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
		notice(`{"sessionId":"other","update":{"sessionUpdate":"usage_update","used":100,"size":1000}}`),
	)
	p.dispatchNotification(
		t.Context(),
		notice(`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","used":12000,"size":200000}}`),
	)
	p.dispatchNotification(
		t.Context(),
		notice(`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","used":-5,"size":200000}}`),
	)

	// Assert nothing is emitted before binding, and flushing after binding emits only the matching valid snapshot.
	require.Empty(t, events)
	p.sessionID = "sess-1"
	p.flushPendingUsage(t.Context())
	require.Len(t, events, 1)
	first := <-events
	require.Equal(t, executionuc.ContextUsageUpdated, first.Kind)
	require.Equal(t, uint64(7), first.HandleEpoch)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(12000)),
		LimitTokens: 200000,
	}), first.ContextUsage)
	require.Nil(t, p.pendingUsage)

	// Act with bound live usage notifications: foreign session ignored, suppressed ignored, valid emits.
	p.dispatchNotification(
		t.Context(),
		notice(`{"sessionId":"other","update":{"sessionUpdate":"usage_update","used":500,"size":1000}}`),
	)
	p.suppressUsage = true
	p.dispatchNotification(
		t.Context(),
		notice(`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","used":99000,"size":200000}}`),
	)
	p.suppressUsage = false
	require.Empty(t, events)

	// Act with a valid bound usage update and assert it publishes ContextUsageUpdated cleanly.
	p.dispatchNotification(
		t.Context(),
		notice(`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","used":0,"size":200000}}`),
	)
	require.Len(t, events, 1)
	second := <-events
	require.Equal(t, executionuc.ContextUsageUpdated, second.Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 200000,
	}), second.ContextUsage)
}

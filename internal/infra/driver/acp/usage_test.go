//go:build !integration

package acp

import (
	"bytes"
	"encoding/json/jsontext"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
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
	require.Nil(t, p.usage.pendingBindCost)
	require.Nil(t, p.usage.pendingBindTurn)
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

// turnUsageMetaProfileStub adapts a mock ACP profile by forwarding _meta directly as the turn usage object.
type turnUsageMetaProfileStub struct {
	Profile
}

// ExtractTurnUsageMeta treats a JSON object _meta payload as the live turn usage object for protocol tests.
func (turnUsageMetaProfileStub) ExtractTurnUsageMeta(meta jsontext.Value) jsontext.Value {
	if len(meta) == 0 || meta.Kind() != jsontext.KindBeginObject {
		return nil
	}
	return meta
}

// TestDecodeACPTokenUsage verifies ACP token usage normalization, inclusive vs non-cached input handling,
// omitted total derivation, negative/all-zero rejection, and cost-preserving accumulation.
func TestDecodeACPTokenUsage(t *testing.T) {
	t.Parallel()

	// Act and assert non-cached input counts (input + cachedRead + cachedWrite + output == total).
	exclusive, ok := decodeACPTokenUsage(jsontext.Value(
		`{"inputTokens":100,"outputTokens":50,"cachedReadTokens":300,` +
			`"cachedWriteTokens":20,"thoughtTokens":15,"totalTokens":470}`,
	))
	require.True(t, ok)
	require.Equal(t, execution.SessionUsage{
		TotalTokens:       mo.Some(int64(470)),
		InputTokens:       mo.Some(int64(420)),
		OutputTokens:      mo.Some(int64(50)),
		CachedInputTokens: mo.Some(int64(300)),
		Cost:              mo.None[execution.SessionCost](),
	}, exclusive)

	// Act and assert inclusive input counts (input already contains cachedRead: 500 + 100 == 600).
	inclusive, ok := decodeACPTokenUsage(jsontext.Value(
		`{"inputTokens":500,"outputTokens":100,"cachedReadTokens":300,` +
			`"cachedWriteTokens":0,"thoughtTokens":0,"totalTokens":600}`,
	))
	require.True(t, ok)
	require.Equal(t, execution.SessionUsage{
		TotalTokens:       mo.Some(int64(600)),
		InputTokens:       mo.Some(int64(500)),
		OutputTokens:      mo.Some(int64(100)),
		CachedInputTokens: mo.Some(int64(300)),
		Cost:              mo.None[execution.SessionCost](),
	}, inclusive)

	// Act and assert omitted totalTokens derives total from normalized input + output.
	derived, ok := decodeACPTokenUsage(jsontext.Value(
		`{"inputTokens":40,"outputTokens":10,"cachedReadTokens":20}`,
	))
	require.True(t, ok)
	require.Equal(t, mo.Some(int64(70)), derived.TotalTokens)
	require.Equal(t, mo.Some(int64(60)), derived.InputTokens)

	// Act and assert negative, all-zero, non-object, and malformed payloads are rejected.
	_, ok = decodeACPTokenUsage(jsontext.Value(`{"inputTokens":-5,"outputTokens":10,"totalTokens":5}`))
	require.False(t, ok)
	_, ok = decodeACPTokenUsage(jsontext.Value(
		`{"inputTokens":0,"outputTokens":0,"cachedReadTokens":0,` +
			`"cachedWriteTokens":0,"thoughtTokens":0,"totalTokens":0}`,
	))
	require.False(t, ok)
	_, ok = decodeACPTokenUsage(jsontext.Value(`null`))
	require.False(t, ok)
	_, ok = decodeACPTokenUsage(jsontext.Value(`not-json`))
	require.False(t, ok)

	// Act and assert addSessionTokens accumulates counters while preserving existing cost.
	base := execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1000)),
		InputTokens:       mo.Some(int64(800)),
		OutputTokens:      mo.Some(int64(200)),
		CachedInputTokens: mo.Some(int64(500)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.42,
			Currency: "USD",
		}),
	}
	summed := addSessionTokens(base, inclusive)
	require.Equal(t, execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1600)),
		InputTokens:       mo.Some(int64(1300)),
		OutputTokens:      mo.Some(int64(300)),
		CachedInputTokens: mo.Some(int64(800)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.42,
			Currency: "USD",
		}),
	}, summed)
}

// TestACPTurnUsageLiveFinalizedResumeAndCoexistence verifies pre-bind flushing, live turn replacement,
// pre-settlement finalization, early steering refusal isolation, compaction preservation, and cost coexistence.
func TestACPTurnUsageLiveFinalizedResumeAndCoexistence(t *testing.T) {
	t.Parallel()

	// Arrange a protocol instance seeded with persisted resumed SessionUsage and TurnUsageMetaProfile.
	baseline := execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1000)),
		InputTokens:       mo.Some(int64(800)),
		OutputTokens:      mo.Some(int64(200)),
		CachedInputTokens: mo.Some(int64(500)),
		Cost:              mo.None[execution.SessionCost](),
	}
	var out bytes.Buffer
	var h handle
	h.process = &proc.Process{}
	h.request = executionuc.LaunchRequest{
		ID:          "sess-resume",
		PhysicalCWD: "/tmp/ws",
		Agent:       "worker",
		Depth:       1,
		Epoch:       9,
		AttemptID:   2,
		BackendID:   "agy-1",

		SessionUsage: mo.Some(baseline),
	}
	ctrl := gomock.NewController(t)
	stubProfile := turnUsageMetaProfileStub{Profile: NewMockProfile(ctrl)}
	sess := NewMockSession(ctrl)
	sess.EXPECT().BeforeTurn().AnyTimes()
	sess.EXPECT().NewBlockFilter().Return(nil).AnyTimes()
	sess.EXPECT().ClassifyTurn(gomock.Any()).DoAndReturn(submission.StandardClassify).AnyTimes()
	p := newProtocol(&h, LaunchSnapshot{}, stubProfile, sess, nil, defaultTimeouts(), "test")
	p.draining = true
	p.sub.SupportsSteering = true
	p.sub.Write = &out
	takeUsageEvents := func() []executionuc.DriverEvent {
		var filtered []executionuc.DriverEvent
		for _, ev := range p.drained {
			if ev.Kind == executionuc.SessionUsageUpdated ||
				ev.Kind == executionuc.ContextUsageUpdated ||
				ev.Kind == executionuc.TurnSettled {
				filtered = append(filtered, ev)
			}
		}
		p.drained = nil
		return filtered
	}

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

	// Act: deliver pre-bind _meta turnUsage for a foreign session and the target session before binding.
	p.dispatchNotification(t.Context(), notice(
		`{"sessionId":"other","update":{"sessionUpdate":"usage_update",`+
			`"_meta":{"inputTokens":999,"outputTokens":1,"totalTokens":1000}}}`,
	))
	p.dispatchNotification(t.Context(), notice(
		`{"sessionId":"agy-1","update":{"sessionUpdate":"usage_update",`+
			`"_meta":{"inputTokens":10,"outputTokens":5,"cachedReadTokens":0,`+
			`"cachedWriteTokens":0,"thoughtTokens":0,"totalTokens":15}}}`,
	))
	require.Empty(t, takeUsageEvents())

	// Assert binding and flushing emits baseline + buffered target turnUsage once (a repeat flush emits nothing).
	p.sessionID = "agy-1"
	p.flushPendingUsage(t.Context())
	preBindEvents := takeUsageEvents()
	require.Len(t, preBindEvents, 1)
	require.Equal(t, executionuc.SessionUsageUpdated, preBindEvents[0].Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(1015)),
		InputTokens:       mo.Some(int64(810)),
		OutputTokens:      mo.Some(int64(205)),
		CachedInputTokens: mo.Some(int64(500)),
		Cost:              mo.None[execution.SessionCost](),
	}), preBindEvents[0].SessionUsage)
	p.flushPendingUsage(t.Context())
	require.Empty(t, takeUsageEvents())

	// Act: submit Turn 1, receive two live updates, then an early steering refusal without usage
	// BEFORE Turn 1 finishes (must NOT commit live pendingTurn prematurely and double-count).
	require.NoError(t, p.sub.Submit(t.Context(), t.Context(), "agy-1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 2,
		Text:      "step",
		Frozen:    "",
		Context:   "",
	}, false))
	p.dispatchNotification(t.Context(), notice(
		`{"sessionId":"agy-1","update":{"sessionUpdate":"usage_update","used":4000,"size":1000000,`+
			`"_meta":{"inputTokens":100,"outputTokens":50,`+
			`"cachedReadTokens":300,"cachedWriteTokens":20,"thoughtTokens":15,"totalTokens":470}}}`,
	))
	// Step 2 replaces step 1's in-flight turnUsage (cumulative within the turn, not additive to step 1).
	p.dispatchNotification(t.Context(), notice(
		`{"sessionId":"agy-1","update":{"sessionUpdate":"usage_update","used":6000,"size":1000000,`+
			`"_meta":{"inputTokens":200,"outputTokens":100,`+
			`"cachedReadTokens":700,"cachedWriteTokens":50,"thoughtTokens":30,"totalTokens":1050}}}`,
	))

	// Assert live cumulative snapshots add each turnUsage onto baseline without double-counting steps.
	step1Events := takeUsageEvents()
	require.Len(t, step1Events, 4)
	require.Equal(t, executionuc.ContextUsageUpdated, step1Events[0].Kind)
	require.Equal(t, executionuc.SessionUsageUpdated, step1Events[1].Kind)
	require.Equal(t, mo.Some(int64(1470)), step1Events[1].SessionUsage.MustGet().TotalTokens)
	require.Equal(t, executionuc.ContextUsageUpdated, step1Events[2].Kind)
	require.Equal(t, executionuc.SessionUsageUpdated, step1Events[3].Kind)
	expectedTurn1 := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(2050)),
		InputTokens:       mo.Some(int64(1750)),
		OutputTokens:      mo.Some(int64(300)),
		CachedInputTokens: mo.Some(int64(1200)),
		Cost:              mo.None[execution.SessionCost](),
	})
	require.Equal(t, expectedTurn1, step1Events[3].SessionUsage)

	// Act: submit a delegated steering request (ID 2) that refuses without usage while Turn 1 (ID 1) stays live.
	require.NoError(t, p.sub.Submit(t.Context(), t.Context(), "agy-1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 3,
		Text:      "early-refused-steer",
		Frozen:    "",
		Context:   "",
	}, false))
	p.dispatchResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"` + submission.StopReasonRefusal + `"}`),
		Error:   nil,
	})
	require.Empty(t, takeUsageEvents())

	// Act: finalize Turn 1 (ID 1) via session/prompt response carrying the authoritative turn usage.
	p.dispatchResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result: jsontext.Value(
			`{"stopReason":"end_turn","usage":{"inputTokens":200,"outputTokens":100,` +
				`"cachedReadTokens":700,"cachedWriteTokens":50,"thoughtTokens":30,"totalTokens":1050}}`,
		),
		Error: nil,
	})

	// Assert finalized SessionUsage emits before TurnSettled with exact 2050 total (not 3100 double-count).
	turn1Settle := takeUsageEvents()
	require.Len(t, turn1Settle, 2)
	require.Equal(t, executionuc.SessionUsageUpdated, turn1Settle[0].Kind)
	require.Equal(t, expectedTurn1, turn1Settle[0].SessionUsage)
	require.Equal(t, executionuc.TurnSettled, turn1Settle[1].Kind)

	// Act: submit Turn 2 where suppressUsage suppresses only context, cost coexists with tokens,
	// and PromptResult omits usage (fallback commits Turn 2's live delta before TurnSettled).
	require.NoError(t, p.sub.Submit(t.Context(), t.Context(), "agy-1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 4,
		Text:      "turn2",
		Frozen:    "",
		Context:   "",
	}, false))
	p.suppressUsage = true
	p.dispatchNotification(t.Context(), notice(
		`{"sessionId":"agy-1","update":{"sessionUpdate":"usage_update","used":9999,"size":1000000,`+
			`"cost":{"amount":0.42,"currency":"USD"},`+
			`"_meta":{"inputTokens":50,"outputTokens":25,`+
			`"cachedReadTokens":100,"cachedWriteTokens":0,"thoughtTokens":0,"totalTokens":175}}}`,
	))
	p.suppressUsage = false
	turn2Live := takeUsageEvents()
	require.Len(t, turn2Live, 1)
	require.Equal(t, executionuc.SessionUsageUpdated, turn2Live[0].Kind)
	expectedTurn2 := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(2225)),
		InputTokens:       mo.Some(int64(1900)),
		OutputTokens:      mo.Some(int64(325)),
		CachedInputTokens: mo.Some(int64(1300)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.42,
			Currency: "USD",
		}),
	})
	require.Equal(t, expectedTurn2, turn2Live[0].SessionUsage)
	p.dispatchResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("3"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})

	// Assert fallback commit preserved Turn 2's live delta and cost before TurnSettled.
	turn2Settle := takeUsageEvents()
	require.Len(t, turn2Settle, 2)
	require.Equal(t, executionuc.SessionUsageUpdated, turn2Settle[0].Kind)
	require.Equal(t, expectedTurn2, turn2Settle[0].SessionUsage)
	require.Equal(t, executionuc.TurnSettled, turn2Settle[1].Kind)
}

//go:build integration

package submission

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestCompactNativeExchange exercises terminal attribution, loss, and cancellation on a real RPC write pipe.
func TestCompactNativeExchange(t *testing.T) {
	t.Parallel()
	scenarios := []string{"no usage", "failure", "interrupted", "unknown status", "refused", "timeout", "stop", "close"}
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) { checkCompactExchange(t, scenario) })
		})
	}
}

// checkCompactExchange drives one native outcome against the serialized transport.
func checkCompactExchange(t *testing.T, scenario string) {
	t.Helper()
	// Arrange a native pipe, an acquired idle thread, a test clock, and a preloaded response stream.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	handleCtx, closeHandle := context.WithCancel(t.Context())
	defer closeHandle()
	frames := make(chan framing.Envelope, 8)
	events := make(chan uc.DriverEvent, 4)
	var loss, uncertain error
	thread := "active-thread"
	transport := &codexsession.Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:        frames,
		ReadScanErr:   nil,
		OnLoss:        func(err error) { loss = err },
		AnswerRequest: func(string) map[string]any { return map[string]any{"result": struct{}{}} },
		OnUsage:       func(ctx context.Context, event uc.DriverEvent) error { return event.Publish(ctx, events) },
		OnRateLimits:  nil,
	}
	state := State{
		Guidance:  Guidance{},
		Transport: transport,
		Plan:      launch.Snapshot{},
		Request:   uc.LaunchRequest{},
		Events:    events,
		Thread:    &thread,
		Seen:      map[string]struct{}{"old": {}},
		Loss:      &loss,
		Uncertain: &uncertain,
		Drained:   nil,
		Acquire:   nil,
		Callbacks: TurnCallbacks{
			ActiveTurnID:     func() string { return "" },
			StartTurn:        nil,
			StartManagedTurn: nil,
			MarkPartitioned:  nil,
			MarkTerminalOnly: nil,
			AdvanceSegment:   nil,
			ClearTurn:        nil,
			Observe: func(context.Context, framing.Envelope) error {
				t.Error("compaction passed a frame to the ordinary turn observer")
				return nil
			},
		},
	}
	feed := func(raw string) {
		t.Helper()
		var f framing.Envelope
		require.NoError(t, json.Unmarshal([]byte(raw), &f))
		frames <- f
	}
	const ack = `{"id":1,"result":{}}`
	if scenario == "refused" {
		feed(`{"id":1,"error":{"code":-32600,"message":"already compacted"}}`)
	} else if scenario == "stop" || scenario == "close" {
		feed(ack)
	} else if scenario != "timeout" {
		feed(`{"method":"turn/started","params":{"threadId":"other","turn":{"id":"other"}}}`)
		feed(`{"method":"turn/started","params":{"threadId":"active-thread","turn":{"id":"old"}}}`)
		feed(`{"method":"item/started","params":{"threadId":"active-thread","turnId":"compact",` +
			`"item":{"id":"summary","type":"contextCompaction"}}}`)
		feed(`{"method":"turn/completed","params":{"threadId":"active-thread",` +
			`"turn":{"id":"old","status":"completed"}}}`)
		feed(`{"method":"error","params":{"threadId":"active-thread","turnId":"compact",` +
			`"error":{"message":"native diagnostic"},"willRetry":false}}`)
		feed(ack)
		statuses := map[string]string{
			"no usage": "completed", "failure": "failed", "interrupted": "interrupted", "unknown status": "unknown",
		}
		terminal := `{"method":"turn/completed","params":{"threadId":"active-thread",` +
			`"turn":{"id":"compact","status":"` + statuses[scenario] + `"}}}`
		if scenario == "no usage" {
			feed(`{"id":"server","method":"fixture/request"}`)
			// A compaction terminal may arrive well past the RPC acknowledgment deadline.
			time.AfterFunc(2*framing.RPCTimeout, func() { feed(terminal) })
		} else {
			feed(terminal)
		}
	}

	// Act and let either caller cancellation, handle closure or the start-only timer fire if relevant.
	result := make(chan error, 1)
	start := time.Now()
	go func() { result <- state.Compact(handleCtx, ctx) }()
	synctest.Wait()
	if scenario == "stop" {
		cancel()
	} else if scenario == "close" {
		closeHandle()
	}
	err = <-result

	// Assert the disposition and usage before reading the native wire request.
	switch scenario {
	case "no usage":
		require.NoError(t, err)
		require.Equal(t, 2*framing.RPCTimeout, time.Since(start))
		require.Len(t, events, 1)
		ev := <-events
		require.Equal(t, uc.ContextUsageUpdated, ev.Kind)
		require.True(t, ev.ContextUsage.IsNone())
		require.Contains(t, state.Seen, "compact")
	case "failure", "interrupted", "refused":
		require.ErrorAs(t, err, new(uc.RefusalError))
		require.NoError(t, loss)
		if scenario == "failure" {
			require.ErrorContains(t, err, "native diagnostic")
		}
	case "timeout":
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, framing.RPCTimeout, time.Since(start))
		require.Same(t, err, loss)
	case "unknown status":
		require.ErrorContains(t, err, "unknown")
		require.Same(t, err, loss)
	case "stop", "close":
		require.ErrorIs(t, err, context.Canceled)
		require.NoError(t, loss)
	}
	require.Empty(t, events)
	require.NoError(t, w.Close())
	scanner := bufio.NewScanner(r)
	require.True(t, scanner.Scan())
	const want = `{"jsonrpc":"2.0","id":1,"method":"thread/compact/start","params":{"threadId":"active-thread"}}`
	require.JSONEq(t, want, scanner.Text())
	if scenario == "no usage" {
		require.True(t, scanner.Scan())
		require.JSONEq(t, `{"jsonrpc":"2.0","id":"server","result":{}}`, scanner.Text())
	}
	require.False(t, scanner.Scan())
	require.NoError(t, scanner.Err())
}

// TestCompactForwardsSessionUsageWhileIsolatingContext checks cumulative usage passes through compaction.
func TestCompactForwardsSessionUsageWhileIsolatingContext(t *testing.T) {
	t.Parallel()
	// Arrange a bound Codex transport whose compaction turn emits a tokenUsage notification carrying both last and total.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	frames := make(chan framing.Envelope, 8)
	events := make(chan uc.DriverEvent, 8)
	var loss, uncertain error
	thread := "active-thread"
	transport := &codexsession.Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:        frames,
		ReadScanErr:   nil,
		OnLoss:        func(e error) { loss = e },
		AnswerRequest: func(string) map[string]any { return map[string]any{"result": struct{}{}} },
		OnUsage:       func(ctx context.Context, event uc.DriverEvent) error { return event.Publish(ctx, events) },
		OnRateLimits:  nil,
	}
	require.NoError(t, transport.BindUsage(t.Context(), thread, 9))
	state := State{
		Guidance:  Guidance{},
		Transport: transport,
		Plan:      launch.Snapshot{},
		Request: uc.LaunchRequest{
			ID:           "chat-1",
			Agent:        "coding",
			Depth:        0,
			Epoch:        9,
			AttemptID:    0,
			BackendID:    thread,
			PhysicalCWD:  "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Events:    events,
		Thread:    &thread,
		Seen:      map[string]struct{}{},
		Loss:      &loss,
		Uncertain: &uncertain,
		Drained:   nil,
		Acquire:   nil,
		Callbacks: TurnCallbacks{
			ActiveTurnID:     func() string { return "" },
			StartTurn:        nil,
			StartManagedTurn: nil,
			MarkPartitioned:  nil,
			MarkTerminalOnly: nil,
			AdvanceSegment:   nil,
			ClearTurn:        nil,
			Observe:          nil,
		},
	}
	feed := func(raw string) {
		t.Helper()
		var f framing.Envelope
		require.NoError(t, json.Unmarshal([]byte(raw), &f))
		frames <- f
	}
	feed(`{"id":1,"result":{}}`)
	feed(`{"method":"turn/started","params":{"threadId":"active-thread","turn":{"id":"compact-1"}}}`)
	feed(`{"method":"thread/tokenUsage/updated","params":{"threadId":"active-thread","turnId":"compact-1",` +
		`"tokenUsage":{"last":{"totalTokens":4500},"total":{"totalTokens":9000,"inputTokens":7000,` +
		`"outputTokens":2000,"cachedInputTokens":3000},"modelContextWindow":100000}}}`)
	feed(
		`{"method":"turn/completed","params":{"threadId":"active-thread","turn":{"id":"compact-1","status":"completed"}}}`,
	)

	// Act by running managed compaction.
	require.NoError(t, state.Compact(t.Context(), t.Context()))

	// Assert SessionUsageUpdated passed through during compaction and ContextUsageUpdated emitted at completion.
	require.Len(t, events, 2)
	sessionEv := <-events
	require.Equal(t, uc.SessionUsageUpdated, sessionEv.Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(9000)),
		InputTokens:       mo.Some(int64(7000)),
		OutputTokens:      mo.Some(int64(2000)),
		CachedInputTokens: mo.Some(int64(3000)),
		Cost:              mo.None[execution.SessionCost](),
	}), sessionEv.SessionUsage)
	ctxEv := <-events
	require.Equal(t, uc.ContextUsageUpdated, ctxEv.Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(4500)),
		LimitTokens: 100000,
	}), ctxEv.ContextUsage)
}

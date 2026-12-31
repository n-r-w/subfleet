//go:build integration

package submission

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/settlement"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedToolStream exercises real Pi framing and dispatch through a complete managed tool lifecycle.
func TestManagedToolStream(t *testing.T) {
	t.Parallel()
	// Arrange a managed attempt and a Pi MCP result whose structured identity overrides the wire name.
	var observation settlement.Observation
	stream := NewStream(SettlementCallbacks{
		Observe:     observation.Observe,
		Reset:       observation.Reset,
		AdvanceTurn: observation.AdvanceTurn,
		Settle:      nil,
	})
	stream.turn.attempt = 9
	events := make(chan uc.DriverEvent, 8)
	transport := NewTransport(nil, nil, 1, false, events)
	transport.managed = &managedSession{}
	result := `{"content":[{"type":"text","text":"fallback"}],"details":{"server":"subfleet",` +
		`"tool":"workflow_inspect"},"structuredContent":{"content":[],` +
		`"structuredContent":{"error":"denied"},"isError":true},"future":{"extra":1}}`
	feed := toolRecordFeeder(t, stream, transport)

	// Act on streamed prose, then the final assistant message containing a replacement and a tool call.
	feed(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"draft"}}`)
	feed(`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse",` +
		`"content":[{"type":"text","text":"final"},{"type":"text","text":"answer"},` +
		`{"type":"toolCall","id":"call","name":"mcp__other__workflow_inspect","arguments":{"path":"draft"}}]}}`)
	// Assert one closure carries the complete replacement on the streamed item before any tool output.
	delta, closed := <-events, <-events
	require.Equal(t, uc.Output, delta.Kind)
	require.True(t, delta.Delta)
	require.Equal(t, "draft", delta.Progress.MustGet().Text)
	require.Equal(t, uc.BlockClosed, closed.Kind)
	require.Equal(t, delta.ItemID, closed.ItemID)
	require.Equal(t, int64(9), closed.AttemptID)
	require.Equal(t, uint64(1), closed.HandleEpoch)
	require.Equal(t, "final\nanswer", closed.Progress.MustGet().Text)
	require.Empty(t, events)

	// Act on the tool start and assert the validated arguments and canonical pending identity.
	feed(`{"type":"tool_execution_start","toolCallId":"call","toolName":"mcp__other__workflow_inspect",` +
		`"args":{"path":"notes.md"}}`)
	require.Len(t, events, 1)
	start := <-events
	started := start.Progress.MustGet()
	require.Equal(t, int64(9), start.AttemptID)
	require.Equal(t, execution.ToolCall, started.Kind)
	require.Equal(t, "other", started.ToolServer)
	require.Equal(t, "workflow_inspect", started.Tool)
	require.Equal(t, map[string]any{"path": "notes.md"}, started.Args)
	require.Equal(t, "notes.md", started.Subject)

	// Act on partial progress and assert the tool remains pending.
	feed(
		`{"type":"tool_execution_update","toolCallId":"call","partialResult":{"content":[{"type":"text","text":"draft"}]}}`,
	)
	require.Empty(t, events)

	// Act on execution end and assert complete raw evidence and a distinct normalized payload.
	feed(
		`{"type":"tool_execution_end","toolCallId":"call","toolName":"mcp__other__workflow_inspect","result":` + result + `}`,
	)
	require.Len(t, events, 1)
	end := <-events
	finished := end.Progress.MustGet()
	require.Equal(t, start.AttemptID, end.AttemptID)
	require.Equal(t, started.ToolID, finished.ToolID)
	require.Equal(t, execution.ToolResult, finished.Kind)
	require.True(t, finished.Failed)
	require.Equal(t, "subfleet", finished.ToolServer)
	require.Equal(t, "workflow_inspect", finished.Tool)
	require.Equal(t, result, finished.Text)
	require.JSONEq(t, `{"error":"denied"}`, finished.ToolOutput)

	// Act on Pi's duplicate tool-result message and assert it cannot settle the same call again.
	feed(`{"type":"message_end","message":{"role":"toolResult","toolCallId":"call",` +
		`"toolName":"mcp__other__workflow_inspect","content":[{"type":"text","text":"fallback"}]}}`)
	require.Empty(t, events)

	// Act on a nested empty search followed by its duplicate final message.
	const search = `{"structuredContent":{"content":[{"type":"text","text":"fallback"}],"structuredContent":{"runs":[]}}}`
	feed(
		`{"type":"tool_execution_end","toolCallId":"search","toolName":"mcp__subfleet__workflow_find","result":` +
			search + `}`,
	)
	feed(`{"type":"message_end","message":{"role":"toolResult","toolCallId":"search"}}`)
	// Assert one result, lossless evidence and an explicitly empty run list.
	require.Len(t, events, 1)
	empty := (<-events).Progress.MustGet()
	require.Len(t, empty.Text, len(search))
	require.Contains(t, empty.Text, search)
	call := subfleetmcp.ParseWorkflowCall("workflow_find", subfleetmcp.Succeeded, nil, empty.ToolOutput)
	require.NotNil(t, call.Runs)
	require.Empty(t, call.Runs)

	// Act on direct application JSON whose content property is not an MCP envelope.
	const application = `{"content":[],"value":"application"}`
	feed(`{"type":"tool_execution_end","toolCallId":"direct","toolName":"mcp__other__direct",` +
		`"result":{"structuredContent":` + application + `}}`)
	// Assert the direct object is preserved instead of being mistaken for a wrapper.
	require.Len(t, events, 1)
	require.JSONEq(t, application, (<-events).Progress.MustGet().ToolOutput)
}

// TestDelegatedToolStream verifies delegated RPC dispatch settles from the final message only.
func TestDelegatedToolStream(t *testing.T) {
	t.Parallel()
	// Arrange a delegated stream and a normal MCP call with a native result message.
	var observation settlement.Observation
	stream := NewStream(SettlementCallbacks{
		Observe:     observation.Observe,
		Reset:       observation.Reset,
		AdvanceTurn: observation.AdvanceTurn,
		Settle:      nil,
	})
	events := make(chan uc.DriverEvent, 4)
	feed := toolRecordFeeder(t, stream, NewTransport(nil, nil, 1, false, events))
	body := `{"role":"toolResult","toolCallId":"call","content":[{"type":"text","text":"denied"}],` +
		`"details":{"error":"denied","request":"kept"},"isError":true}`

	// Act on the assistant's call and the execution notifications that delegated dispatch ignores.
	feed(`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse",` +
		`"content":[{"type":"toolCall","id":"call","name":"mcp__subfleet__workflow_exit"}]}}`)
	feed(`{"type":"tool_execution_start","toolCallId":"call","toolName":"mcp__subfleet__workflow_exit"}`)
	// This peer supplies only a message for the first result.

	// Assert the call is still pending and has exactly one canonical start observation.
	require.Len(t, events, 1)
	start := (<-events).Progress.MustGet()
	require.Equal(t, execution.ToolCall, start.Kind)
	require.Equal(t, "subfleet", start.ToolServer)
	require.Equal(t, "workflow_exit", start.Tool)

	// Act on the final message and assert it settles with canonical identity and raw evidence.
	feed(`{"type":"message_end","message":` + body + `}`)
	require.Len(t, events, 1)
	end := (<-events).Progress.MustGet()
	require.Equal(t, execution.ToolResult, end.Kind)
	require.Equal(t, start.ToolID, end.ToolID)
	require.Equal(t, start.ToolServer, end.ToolServer)
	require.Equal(t, start.Tool, end.Tool)
	require.True(t, end.Failed)
	require.Equal(t, body, end.Text)
	require.Equal(t, "denied", end.ToolOutput)

	// Arrange a second result whose model-facing message omits the middle of the full payload.
	full := `{"structuredContent":{"content":[],"structuredContent":{"run_id":"run","stage":{"id":"plan","goal":"` +
		strings.Repeat("a", 12000) + "middle-sentinel" + strings.Repeat("z", 12000) + `"}}}}`
	const shortened = `{"role":"toolResult","toolCallId":"large","toolName":"mcp__subfleet__workflow_inspect",` +
		`"content":[{"type":"text","text":"shortened"}]}`
	// Act by feeding execution end, then the shortened final message.
	feed(
		`{"type":"tool_execution_end","toolCallId":"large","toolName":"mcp__subfleet__workflow_inspect","result":` +
			full + `}`,
	)
	require.Empty(t, events)
	feed(`{"type":"message_end","message":` + shortened + `}`)
	// Assert a single settlement preserves both observations and the complete stage.
	require.Len(t, events, 1)
	large := (<-events).Progress.MustGet()
	require.Contains(t, large.Text, shortened)
	require.Contains(t, large.Text, full)
	call := subfleetmcp.ParseWorkflowCall("workflow_inspect", subfleetmcp.Succeeded, nil, large.ToolOutput)
	require.Equal(t, "plan", call.StageID)
	require.Contains(t, call.StageSummary, "middle-sentinel")
}

// TestBackgroundToolStream correlates identical launches by native task ID in both stream modes.
func TestBackgroundToolStream(t *testing.T) {
	t.Parallel()
	for _, managed := range []bool{false, true} {
		t.Run(fmt.Sprintf("managed=%t", managed), func(t *testing.T) {
			t.Parallel()
			// Arrange a stream with two calls that used the same command line.
			var observation settlement.Observation
			stream := NewStream(SettlementCallbacks{
				Observe:     observation.Observe,
				Reset:       observation.Reset,
				AdvanceTurn: observation.AdvanceTurn,
				Settle:      nil,
			})
			stream.active = true
			stream.turn.attempt = 9
			events := make(chan uc.DriverEvent, 8)
			transport := NewTransport(nil, nil, 1, false, events)
			if managed {
				transport.managed = &managedSession{}
			}
			feed := toolRecordFeeder(t, stream, transport)
			for _, id := range []string{"first", "second"} {
				// Act by observing a start, a background receipt, and its model-facing duplicate.
				const tool = `"id":"%s","name":"bash","arguments":{"command":"same command"}`
				if managed {
					feed(fmt.Sprintf(`{"type":"tool_execution_start","toolCallId":"%s","toolName":"bash",`+
						`"args":{"command":"same command"}}`, id))
				} else {
					feed(fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse",`+
						`"content":[{"type":"toolCall",`+tool+`}]}}`, id))
				}
				feed(fmt.Sprintf(`{"type":"tool_execution_end","toolCallId":"%s","toolName":"bash",`+
					`"result":{"structuredContent":{"backgrounded":true,"task_id":"task-%s"}}}`, id, id))
				feed(fmt.Sprintf(`{"type":"message_end","message":{"role":"toolResult","toolCallId":"%s"}}`, id))

				// Assert one invocation and one non-terminal update, with no receipt treated as completion.
				require.Len(t, events, 2)
				start := (<-events).Progress.MustGet()
				pending := (<-events).Progress.MustGet()
				require.Equal(t, execution.ToolCall, start.Kind)
				require.Equal(t, execution.ToolCall, pending.Kind)
				require.Equal(t, start.ToolID, pending.ToolID)
				require.True(t, pending.Background)
			}

			var priorTurns int64
			if !managed {
				// Act by transferring a delegated turn before either native completion arrives.
				stream.steering = steeringDelivery{
					attemptID:    10,
					id:           "steer",
					text:         "continue",
					phase:        queueRemoved,
					acknowledged: true,
				}
				delivered := deliverToolStreamSteer(t, stream, transport, events)
				require.Equal(t, int64(10), delivered.AttemptID)
				priorTurns = 1
			}

			// Act by delivering the second command result ahead of the first command result.
			for _, id := range []string{"second", "first"} {
				entry := fmt.Sprintf(`{"type":"custom_message","customType":"background-task-result",`+
					`"details":{"taskId":"task-%s","summary":"finished %s","status":"completed"}}`, id, id)
				feed(`{"type":"entry_appended","entry":` + entry + `}`)
				// Assert each completion retains its own original call and turn, not its delivery order.
				require.Len(t, events, 1)
				event := <-events
				p := event.Progress.MustGet()
				require.Equal(t, execution.ToolResult, p.Kind)
				require.Equal(t, id, p.ToolID)
				require.Equal(t, "finished "+id, p.ToolOutput)
				require.Equal(t, entry, p.Text)
				require.Equal(t, priorTurns, event.PriorTurns)
				if managed {
					require.Equal(t, int64(9), event.AttemptID)
				}
			}
		})
	}
}

// TestManagedSteerIgnoresBackgroundEntry checks completion leaves Steer and the answer item open.
func TestManagedSteerIgnoresBackgroundEntry(t *testing.T) {
	t.Parallel()
	// Arrange a managed attempt whose steer awaits the matching user delivery, with an open text item.
	var observation settlement.Observation
	stream := NewStream(SettlementCallbacks{
		Observe:     observation.Observe,
		Reset:       observation.Reset,
		AdvanceTurn: observation.AdvanceTurn,
		Settle:      nil,
	})
	stream.active = true
	stream.turn.attempt = 9
	events := make(chan uc.DriverEvent, 4)
	transport := NewTransport(nil, nil, 1, false, events)
	transport.Attach(launch.Extension{
		ID:          "",
		Nonce:       "test-nonce",
		WakeCommand: "private",
	}, "", true)
	call, err := newRPCCall(commandSteer, "continue", "", "")
	require.NoError(t, err)
	call.steer = &managedSteer{
		ackSeen:    false,
		operation:  "steer",
		dimensions: nil,
		omission:   nil,
		skill:      nativeCommand{},
		done:       make(chan error, 1),
		delivery: steeringDelivery{
			attemptID:    9,
			id:           call.command.ID,
			text:         "continue",
			phase:        queueRemoved,
			acknowledged: true,
		},
	}
	transport.managed.steer.Store(call)
	feed := toolRecordFeeder(t, stream, transport)
	const delta = `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"chunk"}}`
	feed(delta)
	first := <-events

	// Act by consuming a command completion while the Steer has not yet been delivered.
	completion, ok := framing.DecodeEnvelope([]byte(`{"type":"entry_appended","entry":` +
		`{"type":"custom_message","customType":"background-task-result","content":"continue",` +
		`"details":{"taskId":"orphan","status":"completed"}}}`))
	require.True(t, ok)
	require.NoError(t, consumeToolStreamRecord(t.Context(), stream, transport, completion))
	feed(delta)

	// Assert the command result stays in the attempt, without closing the text item or resolving the Steer.
	require.Len(t, events, 2)
	result := <-events
	require.Equal(t, execution.ToolResult, result.Progress.MustGet().Kind)
	require.Equal(t, first.AttemptID, result.AttemptID)
	require.Equal(t, first.ItemID, (<-events).ItemID)
	require.Empty(t, call.steer.done)

	// Act by receiving coordinator progress and the separately attributed delegation draft.
	progress, ok := framing.DecodeEnvelope([]byte(`{"type":"extension_ui_request","method":"notify",` +
		`"message":"{\"type\":\"progress\",\"nonce\":\"test-nonce\",\"waiting\":false,\"subagents\":1,\"commands\":0}"}`))
	require.True(t, ok)
	require.NoError(t, consumeToolStreamRecord(t.Context(), stream, transport, progress))
	delegation, ok := framing.DecodeEnvelope([]byte(`{"type":"entry_appended","entry":` +
		`{"type":"custom_message","customType":"subfleet-subagent-result","content":"delegated answer",` +
		`"details":{"sessionId":"sf-1","outcome":"completed"}}}`))
	require.True(t, ok)
	require.NoError(t, consumeToolStreamRecord(t.Context(), stream, transport, delegation))

	// Assert telemetry stays in the same attempt and neither notification proves Steer or a Bash result.
	require.Len(t, events, 1)
	want := chat.BackgroundProgress{
		Waiting:   false,
		Subagents: 1,
		Commands:  0,
	}
	require.Equal(t, uc.NewBackgroundProgressEvent(1, first.AttemptID, want), <-events)
	require.Empty(t, call.steer.done)

	// Act by delivering the real user message and assert only this delivery confirms Steer.
	delivered := deliverToolStreamSteer(t, stream, transport, events)
	require.Equal(t, first.AttemptID, delivered.AttemptID)
	require.Equal(t, "steer", delivered.ItemID)
	require.NoError(t, <-call.steer.done)
}

// deliverToolStreamSteer drives a user delivery with the barrier acknowledged by the test consumer.
func deliverToolStreamSteer(
	t *testing.T, stream *Stream, transport *Transport, events <-chan uc.DriverEvent,
) uc.DriverEvent {
	t.Helper()
	boundary, ok := framing.DecodeEnvelope([]byte(`{"type":"message_start","message":` +
		`{"role":"user","content":[{"type":"text","text":"continue"}]}}`))
	require.True(t, ok)
	steered := make(chan error, 1)
	go func() { steered <- consumeToolStreamRecord(t.Context(), stream, transport, boundary) }()
	var delivered uc.DriverEvent
	select {
	case delivered = <-events:
		require.NotNil(t, delivered.Ack)
		delivered.Ack <- nil
		require.Equal(t, uc.SteeringDelivered, delivered.Kind)
	case err := <-steered:
		t.Fatalf("delivery returned without its barrier: %v", err)
	}
	require.NoError(t, <-steered)
	return delivered
}

// consumeToolStreamRecord dispatches a native frame through active-turn and steering routing.
func consumeToolStreamRecord(ctx context.Context, stream *Stream, transport *Transport, record framing.Envelope) error {
	return stream.Consume(ctx, transport, nil, record, func(ctx context.Context, s *Stream, r framing.Envelope) error {
		return s.ObserveRecord(ctx, transport, r)
	})
}

// toolRecordFeeder passes complete records through the framing decoder and driver dispatch.
func toolRecordFeeder(t *testing.T, stream *Stream, transport *Transport) func(string) {
	t.Helper()
	return func(line string) {
		t.Helper()
		record, ok := framing.DecodeEnvelope([]byte(line))
		require.True(t, ok)
		require.NoError(t, stream.ObserveRecord(t.Context(), transport, record))
	}
}

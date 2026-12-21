//go:build integration

package submission

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/settlement"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedToolStream exercises real Pi framing and dispatch through a complete managed tool lifecycle.
func TestManagedToolStream(t *testing.T) {
	t.Parallel()
	// Arrange a managed attempt and a Pi MCP result whose structured identity overrides the wire name.
	var observation settlement.Observation
	stream := NewStream(SettlementCallbacks{
		Observe: observation.Observe,
		Reset:   observation.Reset,
		Settle:  nil,
	})
	stream.turn.attempt = 9
	events := make(chan uc.DriverEvent, 8)
	transport := NewTransport(nil, nil, 1, events)
	transport.managed = &managedSession{}
	result := `{"content":[{"type":"text","text":"fallback"}],"details":{"server":"subfleet",` +
		`"tool":"workflow_inspect","structuredContent":{"error":"denied"}},"isError":true,"future":{"extra":1}}`
	feed := toolRecordFeeder(t, stream, transport)

	// Act on the assistant's intended call and assert no managed call is published before execution starts.
	feed(`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse",` +
		`"content":[{"type":"toolCall","id":"call","name":"mcp__other__workflow_inspect","arguments":{"path":"draft"}}]}}`)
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
}

// TestDelegatedToolStream verifies delegated RPC dispatch settles from the final message only.
func TestDelegatedToolStream(t *testing.T) {
	t.Parallel()
	// Arrange a delegated stream and a normal MCP call with a native result message.
	var observation settlement.Observation
	stream := NewStream(SettlementCallbacks{
		Observe: observation.Observe,
		Reset:   observation.Reset,
		Settle:  nil,
	})
	events := make(chan uc.DriverEvent, 4)
	feed := toolRecordFeeder(t, stream, NewTransport(nil, nil, 1, events))
	body := `{"role":"toolResult","toolCallId":"call","content":[{"type":"text","text":"denied"}],` +
		`"details":{"error":"denied","request":"kept"},"isError":true}`

	// Act on the assistant's call and the execution notifications that delegated dispatch ignores.
	feed(`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse",` +
		`"content":[{"type":"toolCall","id":"call","name":"mcp__subfleet__workflow_exit"}]}}`)
	feed(`{"type":"tool_execution_start","toolCallId":"call","toolName":"mcp__subfleet__workflow_exit"}`)
	feed(`{"type":"tool_execution_end","toolCallId":"call","result":{"content":[]}}`)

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

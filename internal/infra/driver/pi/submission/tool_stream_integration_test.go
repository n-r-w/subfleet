//go:build integration

package submission

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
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
		Observe: observation.Observe,
		Reset:   observation.Reset,
		Settle:  nil,
	})
	stream.turn.attempt = 9
	events := make(chan uc.DriverEvent, 8)
	transport := NewTransport(nil, nil, 1, events)
	transport.managed = &managedSession{}
	result := `{"content":[{"type":"text","text":"fallback"}],"details":{"server":"subfleet",` +
		`"tool":"workflow_inspect"},"structuredContent":{"content":[],` +
		`"structuredContent":{"error":"denied"},"isError":true},"future":{"extra":1}}`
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

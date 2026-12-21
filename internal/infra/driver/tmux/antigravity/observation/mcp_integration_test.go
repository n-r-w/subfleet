//go:build integration

package observation

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestObserveMCPResults verifies canonical identity and lossless failure through the native journal observer.
func TestObserveMCPResults(t *testing.T) {
	t.Parallel()

	// Arrange the journal and acknowledge a turn with no tool observations yet.
	const id = "abcd1234"
	data := t.TempDir()
	journal := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(journal), 0o700))
	obs, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(journal, []byte(
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"ping"}`+"\n",
	), 0o600))
	ack, err := obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	require.NotEmpty(t, ack)
	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_IDLE", 0, 3)

	// Act by observing planner calls and then reconnecting with the checkpoint before their results arrive.
	const planner = `{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","tool_calls":[` +
		`{"name":"mcp_subfleet_bed7ea05_workflow_transition","args":{"to":"verify"}},` +
		`{"name":"mcp_my_server_do_thing","args":{}},{"name":"run_command","args":{}}]}`
	file, err := os.OpenFile(journal, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	_, err = file.WriteString(planner + "\n")
	require.NoError(t, err)
	calls, err := obs.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert the official eager name is canonical and the ambiguous name is not split.
	require.Len(t, calls.Progress, 3)
	require.Equal(t, execution.ToolCall, calls.Progress[0].Kind)
	require.Equal(t, "subfleet", calls.Progress[0].ToolServer)
	require.Equal(t, "workflow_transition", calls.Progress[0].Tool)
	require.Empty(t, calls.Progress[1].ToolServer)
	require.Equal(t, "mcp_my_server_do_thing", calls.Progress[1].Tool)

	// Act by delivering the same MCP envelope for qualified, unqualified and native invocations.
	resumed, err := Restore(
		t.Context(),
		Context{
			DataDir:        data,
			ConversationID: id,
			LogPath:        "",
		},
		calls.Checkpoint,
		true,
	)
	require.NoError(t, err)
	const envelope = `{"structuredContent":{"error":"conflict"},"content":[],"isError":true}`
	_, err = file.WriteString(
		`{"step_index":2,"type":"GENERIC","source":"MODEL","status":"DONE","content":` + envelope + "}\n" +
			`{"step_index":3,"type":"GENERIC","source":"MODEL","status":"DONE","content":` + envelope + "}\n" +
			`{"step_index":4,"type":"GENERIC","source":"MODEL","status":"DONE","content":` + envelope + "}\n",
	)
	require.NoError(t, err)
	results, err := resumed.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert both results recover the invocation identity and only the MCP envelope adds failure and output.
	require.Len(t, results.Progress, 3)
	result := results.Progress[0]
	require.Equal(t, execution.ToolResult, result.Kind)
	require.Equal(t, calls.Progress[0].ToolID, result.ToolID)
	require.Equal(t, "subfleet", result.ToolServer)
	require.Equal(t, "workflow_transition", result.Tool)
	require.True(t, result.Failed)
	require.JSONEq(t, envelope, result.Text)
	require.JSONEq(t, `{"error":"conflict"}`, result.ToolOutput)
	require.Equal(t, calls.Progress[1].ToolID, results.Progress[1].ToolID)
	require.Empty(t, results.Progress[1].ToolServer)
	require.Equal(t, "mcp_my_server_do_thing", results.Progress[1].Tool)
	require.True(t, results.Progress[1].Failed)
	require.JSONEq(t, `{"error":"conflict"}`, results.Progress[1].ToolOutput)
	require.Equal(t, calls.Progress[2].ToolID, results.Progress[2].ToolID)
	require.False(t, results.Progress[2].Failed)
	require.Empty(t, results.Progress[2].ToolOutput)
	require.JSONEq(t, envelope, results.Progress[2].Text)
}

//go:build integration

package settlement

import (
	"context"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedToolEvents verifies normalized results and file arguments survive managed event attribution.
func TestManagedToolEvents(t *testing.T) {
	t.Parallel()
	// Arrange a managed turn and a foreign MCP tool whose name also exists on Subfleet.
	var turn ObservedTurn
	turn.StartManagedTurn("turn", 7)
	var events []uc.DriverEvent
	emit := func(_ context.Context, event uc.DriverEvent) error {
		events = append(events, event)
		return nil
	}
	observe := func(method, item string) {
		t.Helper()
		var frame framing.Envelope
		line := `{"jsonrpc":"2.0","method":"` + method +
			`","params":{"threadId":"thread","turnId":"turn","item":` + item + `}}`
		require.NoError(t, json.Unmarshal([]byte(line), &frame))
		require.NoError(t, turn.Observe(t.Context(), "thread", 1, frame, emit))
	}
	const tool = `{"type":"mcpToolCall","id":"mcp","server":"other","tool":"subagent_start"`
	const result = `{"content":[{"type":"text","text":"denied"}],"isError":true,"_meta":{"keep":true}}`

	// Act on both MCP phases, a duplicate completion, and the start of an independent file change.
	observe(framing.ItemStarted, tool+`}`)
	completion := tool + `,"status":"completed","result":` + result + `,"error":{"message":"native failure"}}`
	observe(framing.ItemCompleted, completion)
	observe(framing.ItemCompleted, completion)
	observe(framing.ItemStarted, `{"type":"fileChange","id":"file","changes":[{"path":"one"},{"path":"two"}]}`)

	// Assert the emitted events retain attempt, identity, raw failure, clean payload and canonical paths.
	require.Len(t, events, 3)
	for _, ev := range events {
		require.Equal(t, int64(7), ev.AttemptID)
	}
	start, end := events[0].Progress.MustGet(), events[1].Progress.MustGet()
	require.Equal(t, execution.ToolCall, start.Kind)
	require.Equal(t, execution.ToolResult, end.Kind)
	for _, p := range []execution.Progress{start, end} {
		require.Equal(t, "mcp", p.ToolID)
		require.Equal(t, "other", p.ToolServer)
		require.Equal(t, "subagent_start", p.Tool)
	}
	require.True(t, end.Failed)
	require.Equal(t, "native failure\n"+result, end.Text)
	require.Equal(t, "native failure\ndenied", end.ToolOutput)
	file := events[2].Progress.MustGet()
	require.Equal(t, []string{"one", "two"}, file.Args["paths"])
	require.Equal(t, []map[string]any{{"path": "one"}, {"path": "two"}}, file.Args["changes"])

	// Act on a canonical workflow read with a distinct native error, then with the same error.
	const read = `{"type":"mcpToolCall","server":"subfleet","tool":"workflow_inspect","status":"failed"`
	const structured = `{"structuredContent":{"error":"denied"},"isError":true}`
	observe(
		framing.ItemCompleted,
		read+`,"id":"distinct","result":`+structured+`,"error":{"message":"native failure"}}`,
	)
	observe(framing.ItemCompleted, read+`,"id":"same","result":`+structured+`,"error":{"message":"denied"}}`)

	// Assert the normalized workflow error includes independent causes once and the raw data is unchanged.
	distinct, same := events[3].Progress.MustGet(), events[4].Progress.MustGet()
	require.Equal(t, "native failure\n"+structured, distinct.Text)
	require.Equal(t, "denied\n"+structured, same.Text)
	require.Equal(t, "native failure\ndenied", distinct.ToolOutput)
	require.Equal(t, "denied", same.ToolOutput)

	// Act on a failure whose native and decoded causes share only one line.
	const overlap = `{"structuredContent":{"error":"shared\nretry later"},"isError":true}`
	observe(framing.ItemCompleted,
		read+`,"id":"overlap","result":`+overlap+`,"error":{"message":"native failure\n shared "}}`)

	// Assert each diagnostic line appears once without changing raw evidence.
	merged := events[5].Progress.MustGet()
	require.Equal(t, "native failure\n shared \n"+overlap, merged.Text)
	require.Equal(t, "native failure\nshared\nretry later", merged.ToolOutput)
}

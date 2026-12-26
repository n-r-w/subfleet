//go:build integration

package generic

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// TestGenericToolNotifications verifies Generic ACP never infers MCP identity or failure from vendor conventions.
func TestGenericToolNotifications(t *testing.T) {
	t.Parallel()

	// Arrange the generic profile and a terminal standard ACP notification with vendor-like data.
	p := Registration().Profile
	c := updates.NewCoalescer(p.NormalizeToolCall, p.NormalizeToolResult, nil)
	const title = "Run mcp_subfleet_workflow_exit"
	const output = `{"content":[{"type":"text","text":"not found"}],"isError":true}`
	const frame = `{"update":{"sessionUpdate":"tool_call","toolCallId":"tc","title":"` + title + `",` +
		`"kind":"other","status":"completed","rawOutput":` + output + `}}`

	// Act by feeding the frame into the configured coalescer.
	event := c.Handle(jsontext.Value(frame), true)

	// Assert ordinary title and raw output survive with no inferred server or MCP failure.
	require.Len(t, event.Outputs, 2)
	require.Equal(t, execution.ToolCall, event.Outputs[0].Kind)
	require.Equal(t, execution.ToolResult, event.Outputs[1].Kind)
	for _, progress := range event.Outputs {
		require.Empty(t, progress.ToolServer)
		require.Equal(t, "tool", progress.Tool)
	}
	require.Equal(t, title, event.Outputs[0].Subject)
	require.JSONEq(t, output, event.Outputs[1].Text)
	require.Empty(t, event.Outputs[1].ToolOutput)
	require.False(t, event.Outputs[1].Failed)
}

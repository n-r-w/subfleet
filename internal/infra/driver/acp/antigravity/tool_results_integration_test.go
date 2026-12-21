//go:build integration

package antigravity

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// TestResultFailureRequiresMCP verifies identical result JSON has different semantics for native and MCP tools.
func TestResultFailureRequiresMCP(t *testing.T) {
	t.Parallel()
	const output = `"{\"content\":[],\"structuredContent\":{\"error\":\"denied\"},\"isError\":true}"`
	for _, title := range []string{"printf fixture", "MCP Tool foreign_operation"} {
		t.Run(title, func(t *testing.T) {
			t.Parallel()
			// Arrange a successful native command or a recognized but unqualified MCP invocation.
			c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)
			c.Handle(
				jsontext.Value(
					`{"update":{"sessionUpdate":"tool_call","toolCallId":"tc","kind":"execute","title":"`+title+`"}}`,
				),
				true,
			)
			// Act on a terminal update with no repeated invocation identity.
			out := c.Handle(
				jsontext.Value(
					`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc","status":"completed","rawOutput":`+output+`}}`,
				),
				true,
			).Outputs
			// Assert the payload's failure applies only to the actual MCP invocation.
			require.Len(t, out, 1)
			require.Equal(t, title != "printf fixture", out[0].Failed)
			require.Empty(t, out[0].ToolServer)
			if title == "printf fixture" {
				require.Empty(t, out[0].ToolOutput)
			} else {
				require.JSONEq(t, `{"error":"denied"}`, out[0].ToolOutput)
			}
		})
	}
}

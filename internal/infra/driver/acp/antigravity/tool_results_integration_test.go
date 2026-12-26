//go:build integration

package antigravity

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// TestToolArgumentOwnership checks MCP inputs and conflicting native aliases.
func TestToolArgumentOwnership(t *testing.T) {
	t.Parallel()

	// Arrange a native call and both forms of MCP calls.
	for _, title := range []string{"run_command", "Run mcp_foreign_find", "MCP Tool find"} {
		c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)
		const args = `{"command":"A","command_line":"B"}`
		input := args
		if title == "MCP Tool find" {
			input = `{"ServerName":"foreign","ToolName":"find","Arguments":` + args + `}`
		}

		// Act on an initial call followed by a replacement with an optional repeated title.
		start := `{"update":{"sessionUpdate":"tool_call","toolCallId":"a","title":"` + title + `","rawInput":`
		call := c.Handle(jsontext.Value(start+input+"}}"), true)
		repeat := ""
		if title == "MCP Tool find" {
			repeat = `"title":"MCP Tool find",`
		}
		end := c.Handle(
			jsontext.Value(
				`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"a",`+
					repeat+`"status":"completed","rawInput":{"command_line":"C"}}}`,
			),
			true,
		)

		// Assert aliases never erase values, and only native inputs are renamed.
		require.Equal(t, map[string]any{"command": "A", "command_line": "B"}, call.Outputs[0].Args)
		key := "command_line"
		if title == "run_command" {
			key = "command"
		}
		require.Equal(t, map[string]any{key: "C"}, end.Outputs[0].Args)
		require.Equal(t, "C", end.Outputs[0].Subject)
	}
}

// TestNativeToolTitles distinguishes Antigravity commands from identifiable names.
func TestNativeToolTitles(t *testing.T) {
	t.Parallel()
	// Arrange descriptive command and file titles with and without structured targets.
	for _, tc := range []struct{ fields, tool, subject string }{
		{`"title":"pwd","kind":"execute"`, "execute", "pwd"},
		{`"title":"run_command","kind":"execute"`, "run_command", ""},
		{`"title":"git status --short","kind":"execute"`, "execute", "git status --short"},
		{`"title":"go test ./...","kind":"execute","rawInput":{"CommandLine":"go test ./..."}`, "execute", "go test ./..."},
		{`"title":"File docs/arch.md","kind":"read","rawInput":{"Path":"/repo/docs/arch.md"}`, "read", "/repo/docs/arch.md"},
	} {
		c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)

		// Act through the ACP boundary with the Antigravity profile.
		event := c.Handle(
			jsontext.Value(`{"update":{"sessionUpdate":"tool_call","toolCallId":"a",`+tc.fields+"}}"),
			true,
		)

		// Assert structured targets take precedence over presentation titles.
		require.Len(t, event.Outputs, 1)
		require.Equal(t, tc.tool, event.Outputs[0].Tool)
		require.Equal(t, tc.subject, event.Outputs[0].Subject)
	}
}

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

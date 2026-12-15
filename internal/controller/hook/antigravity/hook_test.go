//go:build !integration

package antigravity

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

// TestExtractSubfleetToolArgsAndTokens verifies eager/lazy tool matching and nested token extraction.
func TestExtractSubfleetToolArgsAndTokens(t *testing.T) {
	t.Parallel()

	// Arrange eager subfleet call, lazy subfleet call, and unrelated call.
	eager := &toolCallPayload{
		Name:     "mcp_subfleet_subagent_status",
		Args:     jsontext.Value(`{"orchestrator_token":"sfo_eager"}`),
		Result:   nil,
		Response: nil,
		Output:   nil,
	}
	lazy := &toolCallPayload{
		Name: "call_mcp_tool",
		Args: jsontext.Value(
			`{"ServerName":"subfleet","ToolName":"workflow_find","Arguments":{"orchestrator_token":"sfo_lazy"}}`,
		),
		Result:   nil,
		Response: nil,
		Output:   nil,
	}
	lazyOther := &toolCallPayload{
		Name: "call_mcp_tool",
		Args: jsontext.Value(
			`{"ServerName":"asteria","ToolName":"find_symbol","Arguments":{"orchestrator_token":"sfo_other"}}`,
		),
		Result:   nil,
		Response: nil,
		Output:   nil,
	}

	// Act & Assert tool matching and token extraction.
	eagerArgs, ok := extractSubfleetToolArgs(eager)
	require.True(t, ok)
	require.Equal(t, "sfo_eager", hook.ExtractOrchestratorToken(eagerArgs))

	lazyArgs, ok := extractSubfleetToolArgs(lazy)
	require.True(t, ok)
	require.Equal(t, "sfo_lazy", hook.ExtractOrchestratorToken(lazyArgs))

	_, ok = extractSubfleetToolArgs(lazyOther)
	require.False(t, ok)

	// Assert MCP text content array wrapping JSON string is decoded for init responses.
	initContent := jsontext.Value(`{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_from_text\"}"}]}`)
	require.Equal(t, "sfo_from_text", hook.ExtractOrchestratorToken(initContent))
}

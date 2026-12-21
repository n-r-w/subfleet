//go:build integration

package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"os/exec"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
)

const (
	// agyManagedToolScenario emits namespaced MCP observations around real managed invocations.
	agyManagedToolScenario = "managed-tools"
	// agyManagedBridgeEnv supplies a CLI bridge for the in-process daemon's test executable.
	agyManagedBridgeEnv = "MANAGED_CLIENT"
	// agyManagedAlias represents the session-scoped name chosen by the mock ACP peer.
	agyManagedAlias = "subfleet_f5e7b250"
)

// connectAgyBridge discovers tools via the stdio bridge supplied by the session handshake.
func connectAgyBridge(t *testing.T, params jsontext.Value) *mcp.ClientSession {
	t.Helper()
	var session struct {
		Servers []handshake.MCPServer `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal(params, &session))
	if len(session.Servers) == 0 {
		return nil
	}
	require.Len(t, session.Servers, 1)
	spec := session.Servers[0]
	require.Equal(t, "subfleet", spec.Name)
	command := os.Getenv(agyManagedBridgeEnv)
	require.NotEmpty(t, command)
	cmd := exec.CommandContext(t.Context(), command, spec.Args...)
	cmd.Env = cmd.Environ()
	for _, variable := range spec.Env {
		cmd.Env = append(cmd.Env, variable.Name+"="+variable.Value)
	}
	sdk := mcp.NewClient(
		&mcp.Implementation{
			Name:        "antigravity-fixture",
			Version:     "1",
			Title:       "",
			WebsiteURL:  "",
			Icons:       nil,
			Description: "",
		},
		nil,
	)
	bridge, err := sdk.Connect(t.Context(), &mcp.CommandTransport{
		Command: cmd, TerminateDuration: 0, MaxLineLength: 0,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = bridge.Close() })
	_, err = bridge.ListTools(t.Context(), nil)
	require.NoError(t, err)
	return bridge
}

// runAgyManagedTools echoes successful live MCP calls in Antigravity's lazy ACP format.
func runAgyManagedTools(t *testing.T, send func(any), id jsontext.Value, bridge *mcp.ClientSession) {
	t.Helper()
	call := func(tool string, args map[string]any) map[string]any {
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    tool,
			"title":         "MCP Tool " + tool,
			"kind":          "execute",
			"status":        "in_progress",
			"rawInput": map[string]any{
				"ServerName": agyManagedAlias,
				"ToolName":   "mcp_" + agyManagedAlias + "_" + tool,
				"Arguments":  args,
			},
		})
		result, err := bridge.CallTool(t.Context(), &mcp.CallToolParams{
			Meta: mcp.Meta{}, Name: tool, Arguments: args, InputResponses: nil, RequestState: "",
		})
		require.NoError(t, err)
		require.False(t, result.IsError, "%s failed: %v", tool, result.GetError())
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    tool,
			"status":        "completed",
			"rawOutput":     result,
		})
		payload, ok := result.StructuredContent.(map[string]any)
		require.True(t, ok)
		return payload
	}
	cwd, err := os.Getwd()
	require.NoError(t, err)
	init := call("init", map[string]any{})
	token := init["orchestrator_token"]
	run := call("workflow_activate", map[string]any{"orchestrator_token": token, "workflow_id": "sample"})
	child := call("subagent_start", map[string]any{
		"orchestrator_token": token, "subagent": "instructed", "cwd": cwd,
		"description": "managed child", "prompt": "say done",
	})
	call("subagent_wait", map[string]any{
		"orchestrator_token": token, "session_ids": []any{child["session_id"]}, "timeout_seconds": 5,
	})
	call("workflow_exit", map[string]any{
		"orchestrator_token": token, "run_id": run["run_id"], "revision": run["revision"], "reason": "done",
	})
	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "managed tools done")
	sendEndTurn(send, id, submission.StopReasonEndTurn)
}

// agyManagedToolUpdate sends a tool observation for the managed fixture session.
func agyManagedToolUpdate(send func(any), update map[string]any) {
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params:  map[string]any{"sessionId": "agy-sess-1", "update": update},
	})
}

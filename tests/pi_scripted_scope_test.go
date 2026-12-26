//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	"github.com/n-r-w/subfleet/tests/internal/mcp"
)

// TestScriptedPiDelegatedWait checks that a real delegated Pi still observes its own child manually.
func TestScriptedPiDelegatedWait(t *testing.T) {
	t.Parallel()
	// Arrange two levels of delegated Pi callers under one managed chat.
	h, peer, task := startScriptedPi(t, false, false)
	path := "/api/v1/web/tasks/" + task
	const stream = "task"
	openScriptedPiStream(t, h, stream, task, "")
	ready := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
	})
	require.Nil(t, ready.Chat.Error)
	// Assert the same daemon still offers manual wait to an independently connected caller.
	const external = "external"
	h.clients.Reset()
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	_, err = h.clients.ConnectStdio(t.Context(), h.dir, binary.Path, h.daemon.Endpoint(), mcp.StdioRequest{
		Client:            external,
		SessionID:         "",
		Suffix:            "",
		ObserveProgress:   false,
		ObserveDisconnect: false,
		EmptyListener:     false,
	}, binary.Env...)
	require.NoError(t, err)
	tools, err := h.clients.List(t.Context(), struct {
		Client string `json:"client"`
	}{Client: external})
	require.NoError(t, err)
	require.Contains(t, tools, "subagent_wait")
	// Act by delegating through the actual MCP tools in both Pi processes.
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "nested", "text": "Delegate to the worker"})
	parent := nextScriptCall(t, peer, pi.ModelPath)
	parent.Reply(scriptedReply(scriptedStart("outer", "worker", "managed", h.dir)))
	worker := nextScriptCall(t, peer, pi.ChildPath)
	var input struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(worker.Input, &input))
	var waitAvailable bool
	for _, tool := range input.Tools {
		waitAvailable = waitAvailable || tool.Name == "mcp__subfleet__subagent_wait"
	}
	require.True(t, waitAvailable, "delegated model should see the manual wait")
	worker.Reply(scriptedReply(scriptedTool("init", "mcp__subfleet__init", map[string]any{})))
	worker = nextScriptCall(t, peer, pi.ChildPath)
	token := scriptedMCPField(t, worker.Input, "init", "orchestrator_token")
	worker.Reply(scriptedReply(scriptedStart("inner", "helper", token, h.dir)))
	workerID := worker.Session
	leaf := nextScriptCall(t, peer, pi.ChildPath)
	worker = nextScriptCall(t, peer, pi.ChildPath)
	if leaf.Session == workerID {
		leaf, worker = worker, leaf
	}
	require.Equal(t, workerID, worker.Session)
	id := scriptedMCPField(t, worker.Input, "inner", "session_id")
	worker.Reply(scriptedReply(scriptedTool("wait", "mcp__subfleet__subagent_wait", map[string]any{
		"orchestrator_token": token, "session_ids": []string{id}, "timeout_seconds": 8,
	})))
	nextScriptCall(t, peer, pi.ModelPath).Reply(scriptedReply(scriptedText("Awaiting the worker")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		for _, session := range view.Sessions {
			if session.Agent == "worker" && session.Waiting {
				return view.Task.Waiting
			}
		}
		return false
	})
	// Assert the leaf answer reaches the manual wait, then the outer answer resumes the root automatically.
	leaf.Reply(scriptedReply(scriptedText("delegated-leaf-marker")))
	worker = nextScriptCall(t, peer, pi.ChildPath)
	require.Contains(t, string(worker.Input), "delegated-leaf-marker")
	worker.Reply(scriptedReply(scriptedText("delegated-worker-marker")))
	parent = nextDeliveryModel(t, h, peer, path)
	require.Contains(t, string(parent.Input), "delegated-worker-marker")
	parent.Reply(scriptedReply(scriptedText("Nested answer used")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "completed"
	})
}

// scriptedStart builds a request to the actual model-visible start tool.
func scriptedStart(id, agent, token, cwd string) map[string]any {
	return scriptedTool(id, "mcp__subfleet__subagent_start", map[string]any{
		"subagent":           agent,
		"orchestrator_token": token,
		"cwd":                cwd,
		"description":        agent + " fixture",
		"prompt":             "Run " + agent,
	})
}

// scriptedMCPField reads one field from the actual MCP tool reply presented to Pi's model.
func scriptedMCPField(t *testing.T, input jsontext.Value, id, key string) string {
	t.Helper()
	// Non-tool messages may contain string content; only a tool result carries the matching ID.
	var messages struct {
		Messages []jsontext.Value `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(input, &messages))
	for _, raw := range messages.Messages {
		var match struct {
			ID      string `json:"toolCallId"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &match) != nil || match.ID != id {
			continue
		}
		for _, block := range match.Content {
			var fields map[string]jsontext.Value
			if json.Unmarshal([]byte(block.Text), &fields) != nil {
				continue
			}
			var value string
			if json.Unmarshal(fields[key], &value) == nil && value != "" {
				return value
			}
		}
		t.Fatalf("MCP reply %q did not supply field %q: %s", id, key, raw)
	}
	t.Fatalf("MCP reply %q did not supply field %q", id, key)
	return ""
}

//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
)

// TestScriptedPiDeferredMemory verifies Pi defers memory tools until tool_search, survives cold resume,
// and injects delegated guidance by scope.
func TestScriptedPiDeferredMemory(t *testing.T) {
	t.Parallel()

	// Arrange a real managed Pi daemon with session memory enabled and two delegated roles (current vs none).
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	h := newRuntimeCase(t, binary.Path)
	peer := pi.InstallScriptedMemory(t, h.dir)
	h.daemon.SetEnvironment(peer.Environment)
	_, err = h.daemon.Start(t.Context())
	require.NoError(t, err)
	require.NoError(t, pi.WriteScriptedChildMCP(h.dir, binary.Path, h.daemon.Endpoint()))

	options := scriptedHTTP[operator.WebLaunchOptions](t, h, http.MethodGet, "/api/v1/web/launch-options", 200, nil)
	launch := scriptedHTTP[operator.WebReceipt](t, h, http.MethodPost, "/api/v1/web/tasks", 202,
		map[string]any{
			"operation_id": "launch", "configuration": "coding", "cwd": h.dir, "physical_cwd": h.dir,
			"revision": options.Revision,
		})
	task := launch.TaskId
	require.NotEmpty(t, task)
	openScriptedPiStream(t, h, scriptedTaskStream, task, "")
	path := "/api/v1/web/tasks/" + task
	ready := awaitScriptedPiTask(
		t,
		h,
		scriptedTaskStream,
		path,
		func(view operator.WebTaskResponse) bool {
			return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
		},
	)
	require.Nil(t, ready.Chat.Error)

	// Act by sending the first user turn and inspecting the initial model-visible tool list.
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "turn-1", "text": "Inspect memory availability"})
	model := nextScriptCall(t, peer, pi.ModelPath)
	initialTools := scriptedToolNames(t, model.Input)

	// Assert management tools and tool_search are declared upfront while all memory_* tools remain deferred.
	require.Contains(t, initialTools, "mcp__subfleet__init")
	require.Contains(t, initialTools, "mcp__subfleet__subagent_start")
	require.Contains(t, initialTools, "tool_search")
	for _, tool := range []string{
		"mcp__subfleet__memory_recall",
		"mcp__subfleet__memory_get",
		"mcp__subfleet__memory_scan",
		"mcp__subfleet__memory_sessions",
		"mcp__subfleet__memory_sketch",
	} {
		require.NotContains(t, initialTools, tool)
	}

	// Act by loading deferred memory tools via tool_search and invoking memory_sessions directly.
	model.Reply(scriptedReply(scriptedTool("search-mem", "tool_search", map[string]any{"query": "memory"})))
	model = nextScriptCall(t, peer, pi.ModelPath)
	loadedTools := scriptedToolNames(t, model.Input)

	// Assert tool_search declared all five memory tools for direct invocation.
	for _, tool := range []string{
		"mcp__subfleet__memory_recall",
		"mcp__subfleet__memory_get",
		"mcp__subfleet__memory_scan",
		"mcp__subfleet__memory_sessions",
		"mcp__subfleet__memory_sketch",
	} {
		require.Contains(t, loadedTools, tool)
	}

	model.Reply(scriptedReply(scriptedTool("list-sessions", "mcp__subfleet__memory_sessions", map[string]any{})))
	model = nextScriptCall(t, peer, pi.ModelPath)
	require.Contains(t, string(model.Input), `\"sessions\"`)

	// Act by starting one subagent with memory_scope: current and one with ScopeNone using the same prompt.
	const barePrompt = "delegated-bare-prompt"
	model.Reply(scriptedReply(
		scriptedTool("start-worker", "mcp__subfleet__subagent_start", map[string]any{
			"subagent": "worker", "description": "worker with memory", "prompt": barePrompt,
			"orchestrator_token": "managed", "cwd": h.dir,
		}),
		scriptedTool("start-helper", "mcp__subfleet__subagent_start", map[string]any{
			"subagent": "helper", "description": "helper without memory", "prompt": barePrompt,
			"orchestrator_token": "managed", "cwd": h.dir,
		}),
	))
	firstChild := nextScriptCall(t, peer, pi.ChildPath)
	secondChild := nextScriptCall(t, peer, pi.ChildPath)
	firstText := scriptedFirstUserText(t, firstChild.Input)
	secondText := scriptedFirstUserText(t, secondChild.Input)

	// Assert the memory-granted child received prepended guidance while ScopeNone received the bare prompt.
	require.True(t, strings.HasSuffix(firstText, barePrompt))
	require.True(t, strings.HasSuffix(secondText, barePrompt))
	require.NotEqual(t, firstText, secondText)
	require.Contains(t, []string{firstText, secondText}, barePrompt)
	firstChild.Reply(scriptedReply(scriptedText("child-1-done")))
	secondChild.Reply(scriptedReply(scriptedText("child-2-done")))

	model = nextScriptCall(t, peer, pi.ModelPath)
	model.Reply(scriptedReply(scriptedText("Waiting for children")))
	for completed := 0; completed < 2; {
		model = nextDeliveryModel(t, h, peer, path)
		body := string(model.Input)
		if strings.Contains(body, "child-1-done") && strings.Contains(body, "child-2-done") {
			completed = 2
		} else {
			completed++
		}
		model.Reply(scriptedReply(scriptedText("Turn finished")))
	}
	awaitScriptedPiTask(t, h, scriptedTaskStream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.CanSend && view.Chat.Outcome != nil &&
			string(*view.Chat.Outcome) == "completed"
	})

	// Act by restarting the daemon so managed Pi cold-resumes with previously loaded memory tools in its transcript.
	require.NoError(t, h.streams.Close())
	_, err = h.daemon.Stop(t.Context())
	require.NoError(t, err)
	_, err = h.daemon.Start(t.Context())
	require.NoError(t, err)
	openScriptedPiStream(t, h, scriptedTaskStream, task, "")

	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "turn-2", "text": "Continue after restart"})
	resumed := nextScriptCall(t, peer, pi.ModelPath)
	resumed.Reply(scriptedReply(scriptedText("Resumed cleanly")))

	// Assert cold resume succeeds and completes the follow-up turn.
	awaitScriptedPiTask(t, h, scriptedTaskStream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.CanSend && view.Chat.Outcome != nil &&
			string(*view.Chat.Outcome) == "completed" &&
			view.Chat.AttemptId != nil && *view.Chat.AttemptId >= 2
	})
}

// scriptedToolNames extracts the declared tool names from one scripted provider request.
func scriptedToolNames(t *testing.T, raw jsontext.Value) []string {
	t.Helper()
	var input struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(raw, &input))
	names := make([]string, 0, len(input.Tools))
	for _, tool := range input.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// scriptedFirstUserText returns the text content of the first user message sent to a scripted provider.
func scriptedFirstUserText(t *testing.T, raw jsontext.Value) string {
	t.Helper()
	var input struct {
		Messages []struct {
			Role    string         `json:"role"`
			Content jsontext.Value `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(raw, &input))
	for _, msg := range input.Messages {
		if msg.Role != "user" {
			continue
		}
		var text string
		if json.Unmarshal(msg.Content, &text) == nil {
			return text
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		require.NoError(t, json.Unmarshal(msg.Content, &blocks))
		var out strings.Builder
		for _, block := range blocks {
			if block.Type == "text" {
				out.WriteString(block.Text)
			}
		}
		return out.String()
	}
	t.Fatalf("no user message in provider payload: %s", string(raw))
	return ""
}

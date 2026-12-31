//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
)

// TestScriptedPiToolFiltering verifies real managed Pi enforces tools and exclude_tools without breaking
// Subfleet qualification or deferred memory discovery, supports explicit empty allowlists, fails fast when
// a required Subfleet tool is excluded, and preserves filters across cold daemon restart.
func TestScriptedPiToolFiltering(t *testing.T) {
	t.Parallel()

	// Arrange a real managed Pi daemon with session memory enabled and filtered managed profiles.
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	h := newRuntimeCase(t, binary.Path)
	peer := pi.InstallScriptedMemory(t, h.dir)
	cfgPath := filepath.Join(h.dir, "subfleet.yaml")
	rawCfg, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	const (
		origManaged    = "  managed: {coding: {backend: root, model: scripted, max_wait_seconds: 1}}"
		updatedManaged = `  managed:
    coding:
      backend: root
      model: scripted
      max_wait_seconds: 1
      tools: [read, grep]
      exclude_tools: [write]
    mcp_only:
      backend: root
      model: scripted
      max_wait_seconds: 1
      tools: []
    blocked:
      backend: root
      model: scripted
      max_wait_seconds: 1
      exclude_tools: [mcp__subfleet__init]`
	)
	updatedCfg := strings.Replace(string(rawCfg), origManaged, updatedManaged, 1)
	require.NotEqual(t, string(rawCfg), updatedCfg)
	require.NoError(t, os.WriteFile(cfgPath, []byte(updatedCfg), 0o600))

	h.daemon.SetEnvironment(peer.Environment)
	_, err = h.daemon.Start(t.Context())
	require.NoError(t, err)
	require.NoError(t, pi.WriteScriptedChildMCP(h.dir, binary.Path, h.daemon.Endpoint()))

	options := scriptedHTTP[operator.WebLaunchOptions](t, h, http.MethodGet, "/api/v1/web/launch-options", 200, nil)
	launchManaged := func(opID, cfgName, streamName string) (taskID, taskPath string) {
		receipt := scriptedHTTP[operator.WebReceipt](t, h, http.MethodPost, "/api/v1/web/tasks", 202,
			map[string]any{
				"operation_id": opID, "configuration": cfgName, "cwd": h.dir, "physical_cwd": h.dir,
				"revision": options.Revision,
			})
		require.NotEmpty(t, receipt.TaskId)
		openScriptedPiStream(t, h, streamName, receipt.TaskId, "")
		return receipt.TaskId, "/api/v1/web/tasks/" + receipt.TaskId
	}
	awaitReady := func(streamName, taskPath string) {
		ready := awaitScriptedPiTask(
			t,
			h,
			streamName,
			taskPath,
			func(view operator.WebTaskResponse) bool {
				return view.Chat != nil && (view.Chat.Status == "ready" || view.Chat.Error != nil)
			},
		)
		require.Nil(t, ready.Chat.Error)
	}

	// Act by launching the allowlist+denylist profile and inspecting model-visible tools on the first turn.
	const codingStream = "coding-stream"
	codingTask, codingPath := launchManaged("launch-coding", "coding", codingStream)
	awaitReady(codingStream, codingPath)

	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, codingPath+"/messages", 202,
		map[string]any{"operation_id": "coding-turn-1", "text": "Inspect filtered tools"})
	model := nextScriptCall(t, peer, pi.ModelPath)
	initialTools := scriptedToolNames(t, model.Input)

	// Assert allowed built-ins, direct Subfleet tools, and tool_search stay active while disallowed built-ins
	// and deferred memory tools are excluded from initial declarations.
	require.Contains(t, initialTools, "read")
	require.Contains(t, initialTools, "grep")
	require.Contains(t, initialTools, "tool_search")
	require.Contains(t, initialTools, "mcp__subfleet__init")
	require.Contains(t, initialTools, "mcp__subfleet__subagent_start")
	for _, disallowed := range []string{"bash", "edit", "write", "find", "ls", "mcp__subfleet__memory_recall"} {
		require.NotContains(t, initialTools, disallowed)
	}

	// Act by loading deferred memory tools via tool_search and completing the first turn.
	model.Reply(scriptedReply(scriptedTool("search-mem", "tool_search", map[string]any{"query": "memory"})))
	model = nextScriptCall(t, peer, pi.ModelPath)
	loadedTools := scriptedToolNames(t, model.Input)

	// Assert deferred memory tools load cleanly while disallowed built-ins remain absent.
	require.Contains(t, loadedTools, "mcp__subfleet__memory_sessions")
	require.NotContains(t, loadedTools, "bash")
	require.NotContains(t, loadedTools, "write")
	model.Reply(scriptedReply(scriptedText("Filtered turn done")))
	awaitScriptedPiTask(t, h, codingStream, codingPath, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.CanSend && view.Chat.Outcome != nil &&
			string(*view.Chat.Outcome) == "completed"
	})

	// Act by launching the explicit empty allowlist profile (tools: []).
	const mcpOnlyStream = "mcp-only-stream"
	_, mcpOnlyPath := launchManaged("launch-mcp-only", "mcp_only", mcpOnlyStream)
	awaitReady(mcpOnlyStream, mcpOnlyPath)

	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, mcpOnlyPath+"/messages", 202,
		map[string]any{"operation_id": "mcp-only-turn-1", "text": "Inspect empty allowlist"})
	model = nextScriptCall(t, peer, pi.ModelPath)
	emptyAllowTools := scriptedToolNames(t, model.Input)

	// Assert explicit tools: [] removes all Pi built-ins while keeping direct Subfleet tools and tool_search.
	require.Contains(t, emptyAllowTools, "mcp__subfleet__init")
	require.Contains(t, emptyAllowTools, "mcp__subfleet__subagent_start")
	require.Contains(t, emptyAllowTools, "tool_search")
	for _, builtin := range []string{"read", "bash", "edit", "write", "grep", "find", "ls"} {
		require.NotContains(t, emptyAllowTools, builtin)
	}
	model.Reply(scriptedReply(scriptedText("MCP only turn done")))
	awaitScriptedPiTask(t, h, mcpOnlyStream, mcpOnlyPath, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.CanSend && view.Chat.Outcome != nil &&
			string(*view.Chat.Outcome) == "completed"
	})

	// Act by launching a profile whose exclude_tools removes a required Subfleet bridge tool.
	const blockedStream = "blocked-stream"
	_, blockedPath := launchManaged("launch-blocked", "blocked", blockedStream)
	blockedState := awaitScriptedPiTask(
		t,
		h,
		blockedStream,
		blockedPath,
		func(view operator.WebTaskResponse) bool {
			return view.Chat != nil && (view.Chat.Status == "ready" || view.Chat.Error != nil)
		},
	)

	// Assert managed qualification rejects startup when a required Subfleet tool is excluded.
	require.NotNil(
		t,
		blockedState.Chat.Error,
		"status=%s canSend=%t",
		blockedState.Chat.Status,
		blockedState.Chat.CanSend,
	)
	require.NotEqual(t, "ready", blockedState.Chat.Status)

	// Act by restarting the daemon so the coding chat cold-reopens from persisted SQLite state.
	require.NoError(t, h.streams.Close())
	_, err = h.daemon.Stop(t.Context())
	require.NoError(t, err)
	_, err = h.daemon.Start(t.Context())
	require.NoError(t, err)
	openScriptedPiStream(t, h, codingStream, codingTask, "")

	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, codingPath+"/messages", 202,
		map[string]any{"operation_id": "coding-turn-2", "text": "Inspect tools after cold restart"})
	resumed := nextScriptCall(t, peer, pi.ModelPath)
	resumedTools := scriptedToolNames(t, resumed.Input)

	// Assert the saved tool filter survives cold reopen with disallowed built-ins still absent.
	require.Contains(t, resumedTools, "read")
	require.Contains(t, resumedTools, "grep")
	require.Contains(t, resumedTools, "tool_search")
	require.Contains(t, resumedTools, "mcp__subfleet__init")
	for _, disallowed := range []string{"bash", "edit", "write", "find", "ls"} {
		require.NotContains(t, resumedTools, disallowed)
	}
	resumed.Reply(scriptedReply(scriptedText("Resumed filtered cleanly")))
	awaitScriptedPiTask(t, h, codingStream, codingPath, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.CanSend && view.Chat.Outcome != nil &&
			string(*view.Chat.Outcome) == "completed" &&
			view.Chat.AttemptId != nil && *view.Chat.AttemptId >= 2
	})
}

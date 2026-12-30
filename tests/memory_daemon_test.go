//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	mcptest "github.com/n-r-w/subfleet/tests/internal/mcp"
)

// Memory tests use only the public daemon routes for operations and assertions.
const (
	memoryStatusPath  = "/api/v1/web/memory/status"
	memorySearchPath  = "/api/v1/web/memory/search"
	memoryFindPath    = "/api/v1/web/memory/find"
	memoryRebuildPath = "/api/v1/web/memory/rebuild"
	memoryReloadPath  = "/api/v1/reload"
	memoryProjects    = "/api/v1/web/projects"
	memoryTasks       = "/api/v1/web/tasks"
	memoryTaskStream  = "memory-"
	memoryConfigPoll  = 20 * time.Millisecond
)

// newMemoryDaemon selects an in-process real daemon and the scripted Codex native protocol peer.
func newMemoryDaemon(t *testing.T, config string) *runtimeCase {
	t.Helper()
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	h := newRuntimeCase(t, "")
	memoryStateSeed.Copy(t, h.daemon.StateDir())
	_, err = h.codex.InstallManaged(binary.Path, true, false)
	require.NoError(t, err)
	// Memory cases settle arbitrary prompts rather than holding incomplete native turns.
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "memory-replies"), nil, 0o600))
	_, err = preparePi(t.Context(), h, struct{}{})
	require.NoError(t, err)
	if config != "" {
		replaceMemoryConfig(t, h, "", config)
	}
	return h
}

// replaceMemoryConfig updates only the case-local config, preserving fixture drivers.
func replaceMemoryConfig(t *testing.T, h *runtimeCase, old, updated string) {
	t.Helper()
	raw, err := os.ReadFile(h.daemon.ConfigPath())
	require.NoError(t, err)
	cfg := string(raw)
	if old == "" {
		cfg += "\n" + updated
	} else {
		require.Contains(t, cfg, old)
		cfg = strings.Replace(cfg, old, updated, 1)
	}
	require.NoError(t, harness.WriteConfig(h.dir, cfg))
}

// startMemoryDaemon starts or reopens the existing isolated case state.
func startMemoryDaemon(t *testing.T, h *runtimeCase) {
	t.Helper()
	_, err := h.daemon.Start(t.Context())
	require.NoError(t, err)
}

// launchMemoryChat returns a ready managed chat at the specified checkout.
func launchMemoryChat(t *testing.T, h *runtimeCase, cwd, operation string) string {
	t.Helper()
	options := scriptedHTTP[webapi.WebLaunchOptions](
		t,
		h,
		http.MethodGet,
		"/api/v1/web/launch-options",
		http.StatusOK,
		nil,
	)
	launch := scriptedHTTP[webapi.WebReceipt](t, h, http.MethodPost, memoryTasks, http.StatusAccepted,
		map[string]any{
			"operation_id": operation, "configuration": "coding", "cwd": cwd,
			"physical_cwd": cwd, "revision": options.Revision,
		})
	require.NotEmpty(t, launch.TaskId)
	openScriptedPiStream(t, h, memoryTaskStream+launch.TaskId, launch.TaskId, "")
	// A starting chat accepts Send before its native peer establishes the MCP binding.
	const readyStatus = "ready"
	ready := awaitScriptedPiTask(t, h, memoryTaskStream+launch.TaskId, memoryTasks+"/"+launch.TaskId,
		func(view operator.WebTaskResponse) bool {
			return view.Chat != nil && (view.Chat.Status == readyStatus || view.Chat.Error != nil)
		})
	require.Nil(t, ready.Chat.Error)
	return launch.TaskId
}

// sendMemoryTurn submits a prompt and waits for its persisted assistant reply and ready state.
func sendMemoryTurn(t *testing.T, h *runtimeCase, task, operation, prompt string) operator.WebTaskResponse {
	t.Helper()
	path := memoryTasks + "/" + task
	before := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, http.StatusOK, nil)
	cursor := before.Cursor
	scriptedHTTP[webapi.WebReceipt](t, h, http.MethodPost, path+"/messages", http.StatusAccepted,
		map[string]any{"operation_id": operation, "text": prompt})
	return awaitScriptedPiTask(t, h, memoryTaskStream+task, path, func(view operator.WebTaskResponse) bool {
		for _, row := range view.Timeline {
			if row.Cursor > cursor && row.Chat != nil && row.Chat.Text != nil && *row.Chat.Text == "ordinary reply" {
				return view.Chat != nil && view.Chat.CanSend
			}
		}
		return false
	})
}

// beginHeldMemoryTurn waits for a streamed delta while the peer deliberately keeps the turn active.
func beginHeldMemoryTurn(t *testing.T, h *runtimeCase, task string) {
	t.Helper()
	path := memoryTasks + "/" + task
	before := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, http.StatusOK, nil)
	scriptedHTTP[operator.WebReceipt](t, h, http.MethodPost, path+"/messages", http.StatusAccepted,
		map[string]any{"operation_id": "hold-memory-" + task, "text": "hold reply"})
	awaitScriptedPiTask(t, h, memoryTaskStream+task, path, func(view operator.WebTaskResponse) bool {
		if view.Chat == nil || view.Chat.CanSend {
			return false
		}
		return slices.ContainsFunc(view.Timeline, func(row operator.WebTaskActivity) bool {
			return row.Cursor > before.Cursor && row.Chat != nil && row.Chat.Text != nil &&
				strings.HasPrefix(*row.Chat.Text, "ordinary")
		})
	})
}

// finishHeldMemoryTurn releases the peer and awaits its normal settlement.
func finishHeldMemoryTurn(t *testing.T, h *runtimeCase, task string) {
	t.Helper()
	require.NoError(t, harness.WriteFile(h.dir, "finish", "go"))
	view := awaitScriptedPiTask(
		t,
		h,
		memoryTaskStream+task,
		memoryTasks+"/"+task,
		func(view operator.WebTaskResponse) bool {
			return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
		},
	)
	require.Nil(t, view.Chat.Error)
}

// searchMemory queries all eligible roots unless the case narrows the supplied filters.
func searchMemory(t *testing.T, h *runtimeCase, query string, filters url.Values) webapi.WebMemorySearchResponse {
	t.Helper()
	if filters == nil {
		filters = make(url.Values)
	}
	if !filters.Has("scope") {
		filters.Set("scope", "all")
	}
	filters.Set("q", query)
	return scriptedHTTP[webapi.WebMemorySearchResponse](t, h, http.MethodGet, memorySearchPath+"?"+filters.Encode(),
		http.StatusOK, nil)
}

// awaitMemoryStatus polls the public progress endpoint, since indexing has no separate SSE events.
func awaitMemoryStatus(t *testing.T, h *runtimeCase, want func(webapi.WebMemoryStatusResponse) bool) {
	t.Helper()
	pollMemory(t, func() bool {
		status := scriptedHTTP[webapi.WebMemoryStatusResponse](
			t,
			h,
			http.MethodGet,
			memoryStatusPath,
			http.StatusOK,
			nil,
		)
		return want(status)
	})
}

// pollMemory observes persisted state without assuming a fixed amount of processing time.
func pollMemory(t *testing.T, want func() bool) {
	t.Helper()
	ticker := time.NewTicker(memoryConfigPoll)
	defer ticker.Stop()
	deadline := time.NewTimer(harness.Timeout)
	defer deadline.Stop()
	for !want() {
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("timed out waiting for daemon memory state")
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
}

// memoryReady reports the first nonempty derived index with no unfinished embedding backlog.
func memoryReady(status webapi.WebMemoryStatusResponse) bool {
	return status.Index != nil && status.Index.ChunksTotal > 0 && !status.Index.Rebuilding &&
		status.Index.EmbeddingsPending == 0 && status.Index.StorageError == nil
}

// connectMemoryMCP opens the actual streamable HTTP route with a managed or standalone identity.
func connectMemoryMCP(t *testing.T, h *runtimeCase, managed bool) *mcp.ClientSession {
	t.Helper()
	var proof string
	if managed {
		env, err := h.codex.ManagedBridgeEnv()
		require.NoError(t, err)
		_, proof, _ = strings.Cut(env, "=")
		require.NotEmpty(t, proof)
	}
	return mcptest.ConnectHTTP(t, h.daemon.Endpoint(), mcptest.HTTPBinding{
		Proof:     proof,
		Delegated: "",
	})
}

// callMemory invokes a public tool and returns its raw structured reply for disclosure assertions.
func callMemory(t *testing.T, client *mcp.ClientSession, tool string, args map[string]any, denied bool) jsontext.Value {
	t.Helper()
	//nolint:exhaustruct_v5 // Optional SDK metadata is omitted.
	res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	require.NoError(t, err)
	if !denied && res.IsError {
		if len(res.Content) == 1 {
			if text, ok := res.Content[0].(*mcp.TextContent); ok {
				t.Fatalf("%s: %s", tool, text.Text)
			}
		}
		t.Fatalf("%s returned a tool error", tool)
	}
	require.Equal(t, denied, res.IsError, "%s error state", tool)
	if denied {
		raw, marshalErr := json.Marshal(res)
		require.NoError(t, marshalErr)
		return raw
	}
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	return raw
}

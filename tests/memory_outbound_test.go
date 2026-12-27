//go:build integration

package tests

import (
	"encoding/json/jsontext"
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
	"github.com/n-r-w/subfleet/tests/internal/fixtures/memoryprovider"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// The outbound audit distinguishes the included caption from binary and protocol canaries.
const (
	memoryExcludedCanary = "SECRET_EXCLUDED_CANARY"
	memoryBlob           = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ"
	memoryProtocolCanary = "sfo_fixture_history_canary"
	memoryCaption        = "architecture blueprint"
)

// TestMemoryOutboundIsolation verifies startup resumes unfinished embedding work without transmitting excluded text.
func TestMemoryOutboundIsolation(t *testing.T) {
	t.Parallel()
	// Arrange a blocked initial document batch and isolated included/excluded projects.
	provider := memoryprovider.Start(t, "", nil)
	first := provider.PauseNext(memoryDocumentRequest)
	h := newMemoryDaemon(t, providerMemoryConfig(provider.URL))
	includedDir := filepath.Join(h.dir, "included")
	excludedDir := filepath.Join(h.dir, "excluded")
	require.NoError(t, os.Mkdir(includedDir, 0o700))
	require.NoError(t, os.Mkdir(excludedDir, 0o700))
	startMemoryDaemon(t, h)
	included := launchMemoryChat(t, h, includedDir, "included")
	const (
		caption        = "Important conclusion"
		next           = "Next"
		code           = "alpha+beta+2"
		thirdPartyJSON = `{"workflow_id":"build","run_id":"job7","revision":4}`
		jsonImageBlob  = "iVBORw0KGgoAAAANSUhEUgJSONIMAGEBLOBDATA"
	)
	sendMemoryTurn(t, h, included, "image", memoryCaption+"\ndata:image/png;base64,"+memoryBlob+
		"\n"+`{"type":"image","data":"`+jsonImageBlob+`","mimeType":"image/png"}`+
		"\n"+code+"\n"+caption+"\ndata:image/png;base64,"+memoryBlob+"\n"+next+
		"\n"+thirdPartyJSON+
		"\norchestrator_token="+memoryProtocolCanary)
	waitMemorySignal(t, first.Entered)

	// Act by restarting with a genuinely unfinished embedding batch.
	_, err := h.daemon.Stop(t.Context())
	require.NoError(t, err)
	require.NoError(t, h.streams.Close())
	waitMemorySignal(t, first.Canceled)
	startMemoryDaemon(t, h)
	awaitMemoryStatus(t, h, memoryReady)

	// Assert the caption becomes searchable by a cross-language paraphrase after restart.
	hits := searchMemory(t, h, "чертёж", nil).Hits
	require.NotEmpty(t, hits)
	require.Equal(t, included, hits[0].TaskId)
	require.Contains(t, hits[0].Snippet, memoryCaption)
	require.Contains(t, hits[0].Snippet, caption)
	require.Contains(t, hits[0].Snippet, next)
	require.Contains(t, hits[0].Snippet, code)
	require.Contains(t, hits[0].Snippet, thirdPartyJSON)
	require.Contains(t, hits[0].Snippet, "[binary omitted]")
	require.NotContains(t, hits[0].Snippet, memoryProtocolCanary)
	require.NotContains(t, hits[0].Snippet, memoryBlob)
	require.NotContains(t, hits[0].Snippet, jsonImageBlob)

	// Arrange a second project and exclude it before its first settlement.
	excluded := launchMemoryChat(t, h, excludedDir, "excluded")
	view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, memoryTasks+"/"+excluded, http.StatusOK, nil)
	key := view.Task.Project.Key
	scriptedHTTP[webapi.WebProjectMemoryReceipt](t, h, http.MethodPut, memoryProjects+"/"+url.PathEscape(key)+"/memory",
		http.StatusOK, map[string]bool{"excluded": true})
	sendMemoryTurn(t, h, excluded, "private", memoryExcludedCanary)

	// Act by rebuilding from durable data and querying both Web Search and agent rerank.
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryRebuildPath, http.StatusAccepted, nil)
	awaitMemoryStatus(t, h, memoryReady)
	require.Empty(t, searchMemory(t, h, "SECRET_EXCLUDED", url.Values{"exact": {"true"}}).Hits)
	observer := launchMemoryChat(t, h, includedDir, "observer")
	client := connectMemoryMCP(t, h, true)
	raw := callMemory(t, client, memoryRecallTool, map[string]any{"scope": "all", "query": "чертёж"}, false)
	require.NotEqual(t, included, observer)
	require.Contains(t, string(raw), memoryCaption)

	// Assert records include the real caption but no binary, excluded transcript, or protocol token.
	for _, route := range []string{memoryprovider.Embeddings, memoryprovider.Rerank} {
		requests := provider.Requests(route)
		require.True(t, slices.ContainsFunc(requests, func(req memoryprovider.Request) bool {
			return strings.Contains(req.Body, memoryCaption) && strings.Contains(req.Body, caption) &&
				strings.Contains(req.Body, next) && strings.Contains(req.Body, code)
		}), "provider never handled the caption on %s", route)
		for _, req := range requests {
			require.True(t, req.Authorized)
			require.NotContains(t, req.Body, memoryExcludedCanary, "%s contained excluded content", route)
			require.NotContains(t, req.Body, memoryBlob, "%s contained inline binary", route)
			require.NotContains(t, req.Body, jsonImageBlob, "%s contained structured JSON image binary", route)
			require.NotContains(t, req.Body, memoryProtocolCanary, "%s contained the history token", route)
		}
	}
	require.Contains(t, string(raw), caption)
	require.Contains(t, string(raw), next)
	require.Contains(t, string(raw), code)
	require.Contains(t, string(raw), "workflow_id")
	require.Contains(t, string(raw), "job7")
	require.NotContains(t, string(raw), memoryProtocolCanary)
	require.NotContains(t, string(raw), memoryBlob)

	// Arrange a stale derived snapshot like one left behind by a crash after a durable delete.
	require.NoError(t, client.Close())
	require.NoError(t, h.streams.Close())
	_, err = h.daemon.Stop(t.Context())
	require.NoError(t, err)
	database := filepath.Join(h.daemon.StateDir(), "memory.db")
	stale, err := os.ReadFile(database)
	require.NoError(t, err)
	startMemoryDaemon(t, h)
	deleted := scriptedHTTP[webapi.WebTaskDeleteResult](
		t,
		h,
		http.MethodDelete,
		memoryTasks+"/"+included,
		http.StatusOK,
		nil,
	)
	require.Equal(t, []string{included}, deleted.DeletedIds)
	_, err = h.daemon.Stop(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(database, stale, 0o600))

	// Act by reopening over the orphaned derived rows. Assert startup removes them without a manual rebuild.
	startMemoryDaemon(t, h)
	awaitMemoryStatus(t, h, func(status webapi.WebMemoryStatusResponse) bool {
		return status.Index != nil && status.Index.StorageError == nil && status.Index.ChunksTotal == 0
	})
	require.Empty(t, searchMemory(t, h, memoryCaption, nil).Hits)
}

// TestMemoryProviderCredential verifies credentials are sent only as authorization and not echoed in diagnostics.
func TestMemoryProviderCredential(t *testing.T) {
	t.Parallel()
	// Arrange a subprocess-only credential so parallel in-process cases never share it.
	const keyEnv, key = "SUBFLEET_TEST_MEMORY_PROVIDER_KEY", "fixture-provider-credential-2026"
	provider := memoryprovider.Start(t, key, nil)
	cfg := strings.ReplaceAll(
		providerMemoryConfig(provider.URL),
		"    base_url:",
		"    api_key_env: "+keyEnv+"\n    base_url:",
	)
	h := newMemoryDaemon(t, cfg)
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	h.daemon = harness.New(t, h.dir, binary.Path)
	h.daemon.SetEnvironment(append(os.Environ(), keyEnv+"="+key))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch")
	sendMemoryTurn(t, h, task, "seed", memoryDecision)
	awaitMemoryStatus(t, h, memoryReady)
	client := connectMemoryMCP(t, h, true)

	// Act by making the provider echo the submitted bearer value in an otherwise useful error.
	const detail = "Provider denied the operation; retain this detail."
	provider.Respond(memoryprovider.Embeddings, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusForbidden,
			Body:   detail + " " + key,
		}
	})
	recall := callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryLiteral}, false)
	status := scriptedHTTP[webapi.WebMemoryStatusResponse](t, h, http.MethodGet, memoryStatusPath, http.StatusOK, nil)

	// Assert the operator retains the diagnostic detail, without exposing the key in any payload or reply.
	require.NotNil(t, status.Embeddings.Error)
	if strings.Contains(*status.Embeddings.Error, key) || strings.Contains(string(recall), key) {
		t.Fatal("the provider credential was echoed in a public response")
	}
	require.Contains(t, *status.Embeddings.Error, detail)
	require.NotContains(t, string(recall), detail)
	for _, req := range provider.Requests("") {
		require.True(t, req.Authorized, "credential missing from provider authorization")
		if strings.Contains(req.Body, key) {
			t.Fatal("the provider credential was sent in the request body")
		}
	}
}

// TestMemoryRebuildDuringLiveTurn verifies streaming and settlement across rebuild and its embedding pass.
func TestMemoryRebuildDuringLiveTurn(t *testing.T) {
	t.Parallel()
	// Arrange settled durable history and a live native turn with visible answer deltas.
	provider := memoryprovider.Start(t, "", nil)
	h := newMemoryDaemon(t, providerMemoryConfig(provider.URL))
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "manual-compact"), nil, 0o600))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch")
	sendMemoryTurn(t, h, task, "seed", memoryDecision)
	awaitMemoryStatus(t, h, memoryReady)
	beginHeldMemoryTurn(t, h, task)

	// Act by rebuilding from durable data while the chat is still streaming.
	embedding := provider.PauseNext(memoryDocumentRequest)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryRebuildPath, http.StatusAccepted, nil)
	waitMemorySignal(t, embedding.Entered)
	finishHeldMemoryTurn(t, h, task)
	sendMemoryTurn(t, h, task, "followup", "Turnsettledbeacon")

	// Assert both chat operations completed before background embedding resumed, then verify catch-up.
	pollMemory(t, func() bool { return len(searchMemory(t, h, "Turnsettledbeacon", nil).Hits) == 1 })
	embedding.Release()
	awaitMemoryStatus(t, h, memoryReady)
	require.NotEmpty(t, searchMemory(t, h, memoryLiteral, nil).Hits)
	verifyMemoryExclusionRace(t, h, task, provider)
}

// verifyMemoryExclusionRace uses independent HTTP gates to keep both provider calls in flight at opt-out.
func verifyMemoryExclusionRace(t *testing.T, h *runtimeCase, task string, provider *memoryprovider.Server) {
	t.Helper()
	// Arrange one unsettled embedding request and an interactive rerank against the same project.
	client := connectMemoryMCP(t, h, true)
	document := provider.PauseNext(memoryDocumentRequest)
	view := sendMemoryTurn(t, h, task, "race-seed", "Document in flight at exclusion")
	waitMemorySignal(t, document.Entered)
	rerank := provider.PauseNext(func(req memoryprovider.Request) bool { return req.Path == memoryprovider.Rerank })
	denied := make(chan bool, 1)
	go func() {
		//nolint:exhaustruct_v5 // The SDK defaults optional tool request metadata.
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{
			Name: memoryRecallTool, Arguments: map[string]any{"query": memoryLiteral},
		})
		denied <- err != nil || result.IsError
		close(denied)
	}()
	waitMemorySignal(t, rerank.Entered)

	// Act by excluding the project while both requests wait for their release.
	key := view.Task.Project.Key
	receipt := scriptedHTTP[webapi.WebProjectMemoryReceipt](
		t,
		h,
		http.MethodPut,
		memoryProjects+"/"+url.PathEscape(key)+"/memory",
		http.StatusOK,
		map[string]bool{"excluded": true},
	)
	require.True(t, receipt.Excluded)

	// Assert both canceled and the stale rerank cannot return a successful recall.
	waitMemorySignal(t, document.Canceled)
	waitMemorySignal(t, rerank.Canceled)
	select {
	case rejected := <-denied:
		require.True(t, rejected)
	case <-time.After(harness.Timeout):
		t.Fatal("recall did not finish after exclusion")
	}
	callMemory(t, client, memorySessionsTool, nil, true)
	require.Empty(t, searchMemory(t, h, memoryLiteral, nil).Hits)
	before := len(provider.Requests(""))
	sendMemoryTurn(t, h, task, "race-excluded", memoryExcludedCanary)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryRebuildPath, http.StatusAccepted, nil)
	awaitMemoryStatus(t, h, func(status webapi.WebMemoryStatusResponse) bool {
		return status.Index != nil && !status.Index.Rebuilding && status.Index.ChunksTotal == 0
	})
	require.Len(t, provider.Requests(""), before)
}

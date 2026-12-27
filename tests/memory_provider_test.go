//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/memoryprovider"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	wire "github.com/n-r-w/subfleet/tests/internal/operator"
)

// Memory provider configuration prefixes make query and background requests independently controllable.
const (
	memoryEmbeddingModel = "embedding-a"
	memoryDocumentPrefix = "document-a: "
	memoryQueryPrefix    = "question-a: "
	memoryDecision       = "Context compaction keeps the original durable record. Indexbeacon."
	memoryLiteral        = "Indexbeacon"
	memoryParaphrase     = "сжатие контекста"
	memoryRecallTool     = "memory_recall"
	memoryRussianNoise   = "сжатие очередь"
	memoryNoiseCorpus    = "emit memory noise corpus"
	memoryCandidateCap   = 60
	memoryCompoundID     = "AC-3.7"
	memoryAbsentCompound = "zqxw987654_no_such_marker"
	memoryCompoundDecoy  = "There is no such marker here; AC and 3 and 7 appear separately."
	memoryToolNoise      = "log diagnostic очередь recorded"
	memoryRerankModel    = "model: reranker"
	memoryDefaultRerank  = 15
)

// providerMemoryConfig enables both test providers without touching process-wide environment.
func providerMemoryConfig(endpoint string) string {
	const configFormat = `memory:
  enabled: true
  embeddings:
    base_url: %q
    model: %s
    document_prefix: %q
    query_prefix: %q
  reranker:
    base_url: %q
    %s
`
	return fmt.Sprintf(configFormat, endpoint, memoryEmbeddingModel, memoryDocumentPrefix, memoryQueryPrefix,
		endpoint, memoryRerankModel)
}

// memoryDocumentRequest identifies document batches independently of query embedding calls.
func memoryDocumentRequest(req memoryprovider.Request) bool {
	return req.Path == memoryprovider.Embeddings && len(req.Payload.Input) > 0 &&
		strings.HasPrefix(req.Payload.Input[0], "document-")
}

// waitMemorySignal waits for an observed background request or its cancellation.
func waitMemorySignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(harness.Timeout):
		t.Fatal("timed out waiting for memory provider signal")
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

// TestMemoryProviderLifecycle verifies lexical availability, cancellation, model isolation, and reload catch-up.
func TestMemoryProviderLifecycle(t *testing.T) {
	t.Parallel()
	// Arrange a blocked document batch without blocking interactive query embedding.
	provider := memoryprovider.Start(t, "", nil)
	first := provider.PauseNext(memoryDocumentRequest)
	h := newMemoryDaemon(t, providerMemoryConfig(provider.URL))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch")

	// Act by settling a turn while its vectors cannot be persisted.
	sendMemoryTurn(t, h, task, "turn-a", memoryDecision)
	waitMemorySignal(t, first.Entered)

	// Assert lexical search is live, warmup hides ETA, and semantic-only recall waits for vectors.
	warmupStatus := scriptedHTTP[webapi.WebMemoryStatusResponse](
		t,
		h,
		http.MethodGet,
		memoryStatusPath,
		http.StatusOK,
		nil,
	)
	require.NotNil(t, warmupStatus.Index)
	require.Nil(t, warmupStatus.Index.EmbeddingsEtaSeconds)
	require.Nil(t, warmupStatus.Index.RebuildEtaSeconds)
	lexical := searchMemory(t, h, memoryLiteral, nil)
	require.NotEmpty(t, lexical.Hits)
	require.Equal(t, task, lexical.Hits[0].TaskId)
	require.Empty(t, searchMemory(t, h, memoryParaphrase, nil).Hits)
	first.Release()
	awaitMemoryStatus(t, h, memoryReady)
	drainedStatus := scriptedHTTP[webapi.WebMemoryStatusResponse](
		t,
		h,
		http.MethodGet,
		memoryStatusPath,
		http.StatusOK,
		nil,
	)
	require.NotNil(t, drainedStatus.Index)
	require.Nil(t, drainedStatus.Index.EmbeddingsEtaSeconds)
	require.Nil(t, drainedStatus.Index.RebuildEtaSeconds)
	semantic := searchMemory(t, h, memoryParaphrase, nil)
	require.Equal(t, webapi.WebMemorySearchHybrid, semantic.Mode)
	require.NotEmpty(t, semantic.Hits)
	require.Equal(t, task, semantic.Hits[0].TaskId)
	require.True(t, semantic.Hits[0].SemanticOnly)
	client := connectMemoryMCP(t, h, true)
	assertMemoryVectorSketch(t, provider, client)

	// Arrange another old-model batch and block the first new-model document request as well.
	oldBatch := provider.PauseNext(memoryDocumentRequest)
	newBatch := provider.PauseNext(func(req memoryprovider.Request) bool {
		return memoryDocumentRequest(req) && req.Payload.Model == "embedding-b"
	})
	sendMemoryTurn(t, h, task, "turn-b", "A second durable note for restart.")
	waitMemorySignal(t, oldBatch.Entered)
	assertMemoryVectorSketch(t, provider, client)
	const (
		reloadObserver = "reload-observer"
		workspaceEvent = "workspace_changed"
	)
	_, err := openRawSSE(t.Context(), h, wire.OpenRequest{
		Name: reloadObserver,
		Request: wire.Request{
			Method:  http.MethodGet,
			Path:    "/api/v1/web/stream",
			Task:    "",
			Part:    "",
			Query:   nil,
			Headers: map[string]string{"Accept": "text/event-stream"},
		},
	})
	require.NoError(t, err)

	// Act by applying the new model and document prefix with the old batch in flight.
	replaceMemoryConfig(t, h, memoryEmbeddingModel, "embedding-b")
	replaceMemoryConfig(t, h, memoryDocumentPrefix, "document-b: ")
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	waitMemorySignal(t, oldBatch.Canceled)
	waitMemorySignal(t, newBatch.Entered)

	// Assert an already-connected browser is notified and can see the new provider with its backlog.
	_, err = h.streams.Read(t.Context(), wire.StreamRead{
		Name:            reloadObserver,
		Count:           1,
		Event:           workspaceEvent,
		Match:           nil,
		AllowEOF:        false,
		AllowTruncation: false,
	})
	require.NoError(t, err)
	status := scriptedHTTP[webapi.WebMemoryStatusResponse](t, h, http.MethodGet, memoryStatusPath, http.StatusOK, nil)
	require.NotNil(t, status.Embeddings)
	require.NotNil(t, status.Embeddings.Model)
	require.Equal(t, "embedding-b", *status.Embeddings.Model)
	require.NotNil(t, status.Index)
	require.Positive(t, status.Index.EmbeddingsPending)
	require.Empty(t, searchMemory(t, h, memoryParaphrase, nil).Hits)
	newBatch.Release()
	awaitMemoryStatus(t, h, memoryReady)
	require.NotEmpty(t, searchMemory(t, h, memoryParaphrase, nil).Hits)

	// Act by completing a second batch for embedding-b and pausing a third batch to observe background ETA.
	beforeTurnC := scriptedHTTP[webapi.WebMemoryStatusResponse](
		t,
		h,
		http.MethodGet,
		memoryStatusPath,
		http.StatusOK,
		nil,
	)
	require.NotNil(t, beforeTurnC.Index)
	secondBatch := provider.PauseNext(func(req memoryprovider.Request) bool {
		return memoryDocumentRequest(req) && req.Payload.Model == "embedding-b"
	})
	sendMemoryTurn(t, h, task, "turn-c", "A third durable note completes warmup throughput sampling.")
	waitMemorySignal(t, secondBatch.Entered)
	secondBatch.Release()
	awaitMemoryStatus(t, h, func(status webapi.WebMemoryStatusResponse) bool {
		return memoryReady(status) && status.Index.ChunksTotal > beforeTurnC.Index.ChunksTotal
	})
	thirdBatch := provider.PauseNext(func(req memoryprovider.Request) bool {
		return memoryDocumentRequest(req) && req.Payload.Model == "embedding-b"
	})
	sendMemoryTurn(t, h, task, "turn-d", "A fourth durable note waits behind the paused embedding batch.")
	waitMemorySignal(t, thirdBatch.Entered)
	etaStatus := scriptedHTTP[webapi.WebMemoryStatusResponse](
		t,
		h,
		http.MethodGet,
		memoryStatusPath,
		http.StatusOK,
		nil,
	)

	// Assert public status exposes positive embedding ETA while omitting rebuild ETA, then clears it on drain.
	require.NotNil(t, etaStatus.Index)
	require.Positive(t, etaStatus.Index.EmbeddingsPending)
	require.NotNil(t, etaStatus.Index.EmbeddingsEtaSeconds)
	require.Positive(t, *etaStatus.Index.EmbeddingsEtaSeconds)
	require.Nil(t, etaStatus.Index.RebuildEtaSeconds)
	thirdBatch.Release()
	awaitMemoryStatus(t, h, memoryReady)
	clearedETA := scriptedHTTP[webapi.WebMemoryStatusResponse](
		t,
		h,
		http.MethodGet,
		memoryStatusPath,
		http.StatusOK,
		nil,
	)
	require.NotNil(t, clearedETA.Index)
	require.Nil(t, clearedETA.Index.EmbeddingsEtaSeconds)

	// Act by changing only the query prefix, leaving the document basis unchanged.
	before := provider.Requests(memoryprovider.Embeddings)
	replaceMemoryConfig(t, h, memoryQueryPrefix, "question-b: ")
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	require.NotEmpty(t, searchMemory(t, h, memoryParaphrase, nil).Hits)
	after := provider.Requests(memoryprovider.Embeddings)

	// Assert the new prefix is sent immediately and does not invalidate stored vectors.
	require.Len(t, after, len(before)+1)
	require.Equal(t, []string{"question-b: " + memoryParaphrase}, after[len(after)-1].Payload.Input)
	require.True(t, slices.ContainsFunc(after, func(req memoryprovider.Request) bool {
		return req.Payload.Model == "embedding-b" && strings.Contains(req.Body, "document-b: ")
	}))

	// Arrange synthetic query vectors spanning the default 0.45 floor: 0.48 (admitted) and 0.38 (rejected).
	baseVec := memoryprovider.ConceptVector("embedding-b", memoryDecision)
	queryBody := func(cosine, orth float32) string {
		vec := make([]float32, len(baseVec))
		for i, v := range baseVec {
			if v > 0 {
				vec[i] = cosine
				vec[(i+1)%len(baseVec)] = orth
			}
		}
		return fmt.Sprintf(
			`{"data":[{"index":0,"embedding":[%.6f,%.6f,%.6f,%.6f]}]}`,
			vec[0], vec[1], vec[2], vec[3],
		)
	}
	borderlineBody := queryBody(0.48, 0.8772685)
	weakBody := queryBody(0.38, 0.9249865)
	provider.Respond(memoryprovider.Embeddings, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusOK,
			Body:   borderlineBody,
		}
	})
	defer provider.Respond(memoryprovider.Embeddings, nil)

	// Act by querying with a 0.48 cosine vector under the default 0.45 floor.
	borderlineHits := searchMemory(t, h, "rdnjfyhsupaw", nil)

	// Assert default min_score (0.45) admits the 0.48 semantic match.
	require.NotEmpty(t, borderlineHits.Hits)
	require.Equal(t, task, borderlineHits.Hits[0].TaskId)
	require.True(t, borderlineHits.Hits[0].SemanticOnly)

	// Arrange a weaker 0.38 cosine vector below the default 0.45 floor.
	provider.Respond(memoryprovider.Embeddings, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusOK,
			Body:   weakBody,
		}
	})

	// Act by querying with the 0.38 cosine vector under the default 0.45 floor.
	weakRejected := searchMemory(t, h, "rdnjfyhsupaw", nil)

	// Assert default min_score (0.45) discards weak semantic noise.
	require.Empty(t, weakRejected.Hits)

	// Act by hot-reloading a lower min_score (0.35) without invalidating stored document vectors.
	beforeMinScore := provider.Requests(memoryprovider.Embeddings)
	replaceMemoryConfig(t, h, `query_prefix: "question-b: "`, "query_prefix: \"question-b: \"\n    min_score: 0.35")
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	weakAllowed := searchMemory(t, h, "rdnjfyhsupaw", nil)
	afterMinScore := provider.Requests(memoryprovider.Embeddings)

	// Assert the reloaded threshold takes effect immediately with only one query embedding and no re-embedding.
	require.NotEmpty(t, weakAllowed.Hits)
	require.Equal(t, task, weakAllowed.Hits[0].TaskId)
	require.True(t, weakAllowed.Hits[0].SemanticOnly)
	require.Len(t, afterMinScore, len(beforeMinScore)+1)
}

// assertMemoryVectorSketch checks stored-vector sampling without sending an interactive provider request.
func assertMemoryVectorSketch(t *testing.T, provider *memoryprovider.Server, client *mcp.ClientSession) {
	t.Helper()
	count := len(provider.Requests(""))
	sketch := callMemory(t, client, memorySketchTool, map[string]any{"max_chars": 400}, false)
	require.Contains(t, string(sketch), "Context compaction")
	require.Contains(t, string(sketch), "ordinary reply")
	require.Len(t, provider.Requests(""), count)
}

// TestMemoryProviderFallback verifies lexical and hybrid retrieval, reranking, and provider fallback.
func TestMemoryProviderFallback(t *testing.T) {
	t.Parallel()
	// Arrange healthy providers, an indexed managed turn with reasoning and tool outputs, and an authenticated MCP client.
	provider := memoryprovider.Start(t, "", nil)
	h := newMemoryDaemon(t, providerMemoryConfig(provider.URL))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch")
	sendMemoryTurn(t, h, task, "seed", memoryDecision)
	sendMemoryTurn(t, h, task, "compound-decoy", memoryCompoundDecoy)
	// Let the requirement match a term that also appears throughout the tool noise.
	sendMemoryTurn(t, h, task, "compound-match", "Verified diagnostic requirement "+memoryCompoundID)
	sendMemoryTurn(t, h, task, "noise", memoryNoiseCorpus)
	awaitMemoryStatus(t, h, func(status webapi.WebMemoryStatusResponse) bool {
		return memoryReady(status) && status.Index.ChunksTotal > memoryCandidateCap
	})
	client := connectMemoryMCP(t, h, true)

	// Act by searching with default categories over the last 24 hours.
	initial := len(provider.Requests(""))
	defaultHybrid := searchMemory(t, h, memoryRussianNoise, url.Values{"period": {"1d"}})

	// Assert default search returns the cross-lingual prose decision without auxiliary hits.
	require.NotEmpty(t, defaultHybrid.Hits)
	assert.Contains(t, defaultHybrid.Hits[0].Snippet, memoryDecision)
	assert.True(t, defaultHybrid.Hits[0].SemanticOnly)
	for _, hit := range defaultHybrid.Hits {
		require.NotEqual(t, webapi.WebMemoryToolOutput, hit.BlockKind)
		require.NotEqual(t, webapi.WebMemoryThinking, hit.BlockKind)
	}

	// Act by combining messages and tool outputs across the noise corpus.
	hybrid := searchMemory(t, h, memoryRussianNoise, url.Values{
		"block_kind": {"conversation", "tool_output"},
		"period":     {"1d"},
	})

	// Assert the cross-lingual decision ranks first alongside deduplicated tool outputs and no rerank calls.
	require.Greater(t, len(hybrid.Hits), memoryDefaultRerank, "the reranker floor scenario needs an unscored tail")
	assert.Contains(t, hybrid.Hits[0].Snippet, memoryDecision)
	assert.True(t, hybrid.Hits[0].SemanticOnly)
	seen := make(map[int64]bool)
	for _, hit := range hybrid.Hits {
		if hit.BlockKind == webapi.WebMemoryToolOutput {
			require.False(t, seen[hit.AnchorCursor], "overlapping windows repeated one tool output")
			seen[hit.AnchorCursor] = true
		}
	}
	require.NotEmpty(t, seen)
	require.Len(t, provider.Requests(""), initial+2)
	require.Empty(t, provider.Requests(memoryprovider.Rerank))

	// Assert tool outputs and reasoning passages stay out of document embedding requests.
	const thinkingNoiseMarker = "Reasoning trace about очередь scheduling"
	for _, req := range provider.Requests(memoryprovider.Embeddings) {
		require.NotContains(t, req.Body, memoryToolNoise)
		require.NotContains(t, req.Body, thinkingNoiseMarker)
	}

	// Act by querying tool-only, thinking-only, and Exact modes.
	toolOnly := searchMemory(t, h, "очередь", url.Values{"block_kind": {"tool_output"}})
	thinkingOnly := searchMemory(t, h, "очередь", url.Values{"block_kind": {"thinking"}})
	exactHits := searchMemory(t, h, memoryLiteral, url.Values{"exact": {"true"}})

	// Assert auxiliary-only and Exact queries return matching passages without calling query embeddings.
	require.Equal(t, webapi.WebMemorySearchFullText, toolOnly.Mode)
	require.NotEmpty(t, toolOnly.Hits)
	require.Equal(t, webapi.WebMemorySearchFullText, thinkingOnly.Mode)
	require.NotEmpty(t, thinkingOnly.Hits)
	require.Equal(t, webapi.WebMemoryThinking, thinkingOnly.Hits[0].BlockKind)
	require.Contains(t, thinkingOnly.Hits[0].Snippet, thinkingNoiseMarker)
	require.NotEmpty(t, exactHits.Hits)
	require.Len(t, provider.Requests(""), initial+2)

	// Act by calling MCP memory_recall with default, mixed, and invalid empty block_types.
	agentRaw := callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryRussianNoise}, false)
	agentMixedRaw := callMemory(t, client, memoryRecallTool, map[string]any{
		"query":       memoryRussianNoise,
		"block_types": []string{"conversation", "tool_output"},
	}, false)
	callMemory(t, client, memoryRecallTool, map[string]any{
		"query":       memoryRussianNoise,
		"block_types": []string{},
	}, true)

	// Assert default recall returns only conversation prose while mixed recall includes tool outputs.
	require.Len(t, provider.Requests(memoryprovider.Rerank), 2)
	var agent, agentMixed providerRecallPayload
	require.NoError(t, json.Unmarshal(agentRaw, &agent))
	require.NoError(t, json.Unmarshal(agentMixedRaw, &agentMixed))
	require.NotEmpty(t, agent.Hits)
	assert.True(t, slices.ContainsFunc(agent.Hits, func(hit providerRecallHit) bool {
		return strings.Contains(hit.Snippet, memoryDecision)
	}))
	for _, hit := range agent.Hits {
		require.NotEqual(t, "tool_output", hit.BlockType)
		require.NotEqual(t, "thinking", hit.BlockType)
	}
	require.NotEmpty(t, agentMixed.Hits)
	assert.True(t, slices.ContainsFunc(agentMixed.Hits, func(hit providerRecallHit) bool {
		return strings.Contains(hit.Snippet, memoryDecision)
	}))
	assert.True(t, slices.ContainsFunc(agentMixed.Hits, func(hit providerRecallHit) bool {
		return hit.BlockType == "tool_output"
	}))
	assertMemoryRerankLimit(t, provider, client)

	// Act by failing embeddings while leaving the reranker healthy.
	const embeddingError = "fixture embeddings rejected the input; downstream trace e-42"
	provider.Respond(memoryprovider.Embeddings, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusServiceUnavailable,
			Body:   embeddingError,
		}
	})
	out := searchMemory(t, h, memoryLiteral, nil)
	recall := callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryLiteral}, false)

	// Assert lexical results survive and settings preserve the provider's original error independently.
	require.Equal(t, webapi.WebMemorySearchFallback, out.Mode)
	require.NotEmpty(t, out.Hits)
	require.NotContains(t, string(recall), embeddingError)
	require.Contains(t, string(recall), memoryLiteral)
	status := scriptedHTTP[webapi.WebMemoryStatusResponse](t, h, http.MethodGet, memoryStatusPath, http.StatusOK, nil)
	require.NotNil(t, status.Embeddings.Error)
	require.Contains(t, *status.Embeddings.Error, embeddingError)
	require.Equal(t, webapi.WebMemoryProviderUnavailable, status.Embeddings.Status)
	require.Equal(t, webapi.WebMemoryProviderHealthy, status.Reranker.Status)
	assertMemoryCompoundFTS(t, h)

	// Act by recovering embeddings and failing only the reranker.
	const rerankerError = "fixture reranker is unavailable; downstream trace r-73"
	provider.Respond(memoryprovider.Embeddings, nil)
	provider.Respond(memoryprovider.Rerank, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusBadGateway,
			Body:   rerankerError,
		}
	})
	recall = callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryParaphrase}, false)
	status = scriptedHTTP[webapi.WebMemoryStatusResponse](t, h, http.MethodGet, memoryStatusPath, http.StatusOK, nil)

	// Assert semantic results survive with only reranking degraded.
	require.Contains(t, string(recall), memoryDecision)
	require.NotContains(t, string(recall), rerankerError)
	require.Equal(t, webapi.WebMemoryProviderHealthy, status.Embeddings.Status)
	require.Equal(t, webapi.WebMemoryProviderUnavailable, status.Reranker.Status)
	require.NotNil(t, status.Reranker.Error)
	require.Contains(t, *status.Reranker.Error, rerankerError)

	// Act with a malformed reranking index, then assert hybrid results still survive.
	provider.Respond(memoryprovider.Rerank, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusOK,
			Body:   `{"results":[{"index":999,"relevance_score":1}]}`,
		}
	})
	recall = callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryParaphrase}, false)
	require.Contains(t, string(recall), memoryDecision)

	// Act by returning a null embedding coordinate, then assert real lexical fallback.
	provider.Respond(memoryprovider.Embeddings, func(memoryprovider.Request) memoryprovider.Reply {
		return memoryprovider.Reply{
			Status: http.StatusOK,
			Body:   `{"data":[{"index":0,"embedding":[1,null]}]}`,
		}
	})
	out = searchMemory(t, h, memoryLiteral, nil)
	require.Equal(t, webapi.WebMemorySearchFallback, out.Mode)
	require.NotEmpty(t, out.Hits)

	provider.Respond(memoryprovider.Embeddings, nil)
	assertMemoryRerankFloorReload(t, h, provider, client)
}

// providerRecallHit decodes hit identity used by the provider assertions.
type providerRecallHit struct {
	BlockType string `json:"block_type"`
	Snippet   string `json:"snippet"`
}

// providerRecallPayload decodes the wire hits and optional continuation indicator.
type providerRecallPayload struct {
	Hits    []providerRecallHit `json:"hits"`
	HasMore bool                `json:"has_more"`
}

// assertMemoryRerankLimit verifies the reranker request scales with the requested recall limit.
func assertMemoryRerankLimit(t *testing.T, provider *memoryprovider.Server, client *mcp.ClientSession) {
	t.Helper()
	// Arrange a tool-only query whose matching corpus already saturates the candidate pool.
	const query = "очередь"
	args := map[string]any{"query": query, "block_types": []string{"tool_output"}}
	before := len(provider.Requests(memoryprovider.Rerank))

	// Act with an omitted limit, then an explicit limit of ten.
	callMemory(t, client, memoryRecallTool, args, false)
	args["limit"] = 10
	callMemory(t, client, memoryRecallTool, args, false)

	// Assert the provider received the default and scaled candidate counts.
	calls := provider.Requests(memoryprovider.Rerank)[before:]
	require.Len(t, calls, 2)
	require.Len(t, calls[0].Payload.Documents, memoryDefaultRerank)
	require.Len(t, calls[1].Payload.Documents, 20)
}

// assertMemoryRerankFloorReload checks cutoff, ordering, and vector reuse through the public APIs.
func assertMemoryRerankFloorReload(
	t *testing.T, h *runtimeCase, provider *memoryprovider.Server, client *mcp.ClientSession,
) {
	t.Helper()
	// Arrange scores with the earlier hybrid decision below one tool result, but both above the new floor.
	provider.Respond(memoryprovider.Rerank, memoryRerankLogits)
	defer provider.Respond(memoryprovider.Rerank, nil)
	args := map[string]any{
		"query":       memoryRussianNoise,
		"block_types": []string{"conversation", "tool_output"},
	}

	// Act and assert: without a floor, lower-scored results still fill the default page.
	var unfiltered providerRecallPayload
	require.NoError(t, json.Unmarshal(callMemory(t, client, memoryRecallTool, args, false), &unfiltered))
	require.Len(t, unfiltered.Hits, 5)
	require.True(t, unfiltered.HasMore)
	before := len(provider.Requests(memoryprovider.Embeddings))

	// Act by applying the negative threshold without reconnecting the caller.
	const floorConfig = memoryRerankModel + "\n    min_score: -5.0"
	replaceMemoryConfig(t, h, memoryRerankModel, floorConfig)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	var filtered providerRecallPayload
	require.NoError(t, json.Unmarshal(callMemory(t, client, memoryRecallTool, args, false), &filtered))
	status := scriptedHTTP[webapi.WebMemoryStatusResponse](t, h, http.MethodGet, memoryStatusPath, http.StatusOK, nil)

	// Assert score order, no lower-scored or unscored tail, and immediate use of the stored semantic vector.
	require.Len(t, filtered.Hits, 2)
	require.Equal(t, "tool_output", filtered.Hits[0].BlockType)
	require.Contains(t, filtered.Hits[1].Snippet, memoryDecision)
	require.False(t, filtered.HasMore)
	require.True(t, memoryReady(status))
	calls := provider.Requests(memoryprovider.Embeddings)[before:]
	require.Len(t, calls, 1)
	require.Equal(t, []string{memoryQueryPrefix + memoryRussianNoise}, calls[0].Payload.Input)

	// Arrange the same durable corpus and cutoff with only the reranker configured.
	const rerankerOnly = "memory:\n  enabled: true\n  reranker:\n    base_url: %q\n    %s\n"
	previous := strings.Replace(providerMemoryConfig(provider.URL), memoryRerankModel, floorConfig, 1)
	replaceMemoryConfig(t, h, previous, fmt.Sprintf(rerankerOnly, provider.URL, floorConfig))
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)

	// Act with a mixed lexical query that matches both the requirement and the tool noise.
	args["query"] = "diagnostic"
	before = len(provider.Requests(memoryprovider.Embeddings))
	var lexical providerRecallPayload
	require.NoError(t, json.Unmarshal(callMemory(t, client, memoryRecallTool, args, false), &lexical))

	// Assert the lower-ranked lexical requirement still gets scored and survives the floor.
	require.Len(t, lexical.Hits, 2)
	require.Contains(t, lexical.Hits[1].Snippet, memoryCompoundID)
	require.False(t, lexical.HasMore)
	require.Len(t, provider.Requests(memoryprovider.Embeddings), before)

	// Act by recalling tokenless punctuation from the same tool output corpus.
	before = len(provider.Requests(memoryprovider.Rerank))
	var literal providerRecallPayload
	require.NoError(t, json.Unmarshal(callMemory(t, client, memoryRecallTool, map[string]any{
		"query": ";", "block_types": []string{"tool_output"},
	}, false), &literal))

	// Assert the default scoring window is filled and only the passing tool output survives.
	rerankCalls := provider.Requests(memoryprovider.Rerank)[before:]
	require.Len(t, rerankCalls, 1)
	require.Len(t, rerankCalls[0].Payload.Documents, memoryDefaultRerank)
	require.Len(t, literal.Hits, 1)
	require.Equal(t, "tool_output", literal.Hits[0].BlockType)
	require.False(t, literal.HasMore)
}

// memoryRerankLogits admits fixture decisions and just one tool passage.
func memoryRerankLogits(req memoryprovider.Request) memoryprovider.Reply {
	type score struct {
		Index int     `json:"index"`
		Logit float64 `json:"relevance_score"`
	}
	results := make([]score, 0, len(req.Payload.Documents))
	var toolScored bool
	for i, doc := range req.Payload.Documents {
		logit := -9.0
		switch {
		case strings.Contains(doc, memoryDecision) || strings.Contains(doc, memoryCompoundID):
			logit = -3.0
		case !toolScored && strings.Contains(doc, memoryToolNoise):
			logit = -1.0
			toolScored = true
		}
		results = append(results, score{
			Index: i,
			Logit: logit,
		})
	}
	body, err := json.Marshal(map[string][]score{"results": results})
	if err != nil {
		return memoryprovider.Reply{
			Status: http.StatusInternalServerError,
			Body:   err.Error(),
		}
	}
	return memoryprovider.Reply{
		Status: http.StatusOK,
		Body:   string(body),
	}
}

// assertMemoryCompoundFTS exercises ranked lexical search while embeddings are unavailable.
func assertMemoryCompoundFTS(t *testing.T, h *runtimeCase) {
	t.Helper()
	// Act with a component word, an absent compound, and the indexed compound.
	const component = "marker"
	decoy := searchMemory(t, h, component, nil)
	absent := searchMemory(t, h, memoryAbsentCompound, nil)
	match := searchMemory(t, h, memoryCompoundID, nil)

	// Assert the indexed decoy is searchable but neither compound matches its separated words.
	require.Len(t, decoy.Hits, 1)
	require.Contains(t, decoy.Hits[0].Snippet, memoryCompoundDecoy)
	require.Equal(t, webapi.WebMemorySearchFallback, absent.Mode)
	require.Empty(t, absent.Hits)
	require.Equal(t, webapi.WebMemorySearchFallback, match.Mode)
	require.Len(t, match.Hits, 1)
	require.Contains(t, match.Hits[0].Snippet, memoryCompoundID)
}

// TestMemoryCorruptIndexRecovery verifies that startup preserves chat availability and online rebuild recovers search.
func TestMemoryCorruptIndexRecovery(t *testing.T) {
	t.Parallel()
	// Arrange a corrupt disposable index and a legacy archived root with no project registry row.
	h := newMemoryDaemon(t, "")
	require.NoError(t, os.MkdirAll(h.daemon.StateDir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(h.daemon.StateDir(), "memory.db"), []byte("not a database"), 0o600))
	const archived = "orch-900"
	const seedArchive = `INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,archived_at_ms)
 VALUES ('orch-900',1,'/missing-legacy-memory-project',2);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('orch-900','coding');`
	require.NoError(t, h.daemon.ExecSetupSQL(t.Context(), seedArchive))
	startMemoryDaemon(t, h)
	verifyMemoryArchivedPolicy(t, h, archived)
	task := launchMemoryChat(t, h, h.dir, "launch")

	// Act by settling a real chat turn with the index unavailable.
	before := sendMemoryTurn(t, h, task, "seed", memoryDecision)
	awaitMemoryStatus(t, h, func(status webapi.WebMemoryStatusResponse) bool {
		return status.Index != nil && status.Index.StorageError != nil
	})

	// Act by starting a rebuild without restarting the daemon or altering saved history.
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryRebuildPath, http.StatusAccepted, nil)
	awaitMemoryStatus(t, h, memoryReady)

	// Assert derived lexical search is restored and the durable transcript is unchanged.
	out := searchMemory(t, h, memoryLiteral, nil)
	require.Equal(t, webapi.WebMemorySearchFullText, out.Mode)
	require.NotEmpty(t, out.Hits)
	view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, memoryTasks+"/"+task, http.StatusOK, nil)
	require.Equal(t, before.Timeline, view.Timeline)
}

// verifyMemoryArchivedPolicy checks policy upsert without promoting a historical-only project.
func verifyMemoryArchivedPolicy(t *testing.T, h *runtimeCase, task string) {
	t.Helper()
	// Arrange a project key found only through archived history.
	path := memoryTasks + "/" + task
	view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, http.StatusOK, nil)
	key := view.Task.Project.Key
	project := memoryProjects + "/" + url.PathEscape(key)
	// Undo startup backfill for this archived fixture so the PUT exercises its historical-origin fallback.
	db, closeDB, err := h.daemon.AcquireSQLDB(t.Context())
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "DELETE FROM projects WHERE key=?", key)
	require.NoError(t, closeDB())
	require.NoError(t, err)
	before := scriptedHTTP[webapi.WebProjectSummary](t, h, http.MethodGet, project+"/summary", http.StatusOK, nil)
	require.False(t, before.Registered)
	require.Equal(t, 1, before.ArchivedCount)

	// Act by excluding the implicit archived project.
	receipt := scriptedHTTP[webapi.WebProjectMemoryReceipt](t, h, http.MethodPut, project+"/memory",
		http.StatusOK, map[string]bool{"excluded": true})

	// Assert the saved policy is read back without making the project explicit or losing its archive.
	require.True(t, receipt.Excluded)
	detail := scriptedHTTP[webapi.WebProjectDetail](t, h, http.MethodGet, project, http.StatusOK, nil)
	require.False(t, detail.Explicit)
	require.True(t, detail.MemoryExcluded)
	updated := scriptedHTTP[webapi.WebProjectSummary](t, h, http.MethodGet, project+"/summary", http.StatusOK, nil)
	require.Equal(t, 1, updated.ArchivedCount)
	require.True(t, updated.Project.MemoryExcluded)
}

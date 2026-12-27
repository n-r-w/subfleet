//go:build integration

package memory_test

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	webctrl "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/memoryhttp"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/memorydb"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// TestMemoryRoundTrip verifies the durable-index-provider chain, reload, and quarantine at the write fence.
func TestMemoryRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange real history and index stores plus an independently controlled loopback provider.
	source, db := memoryHistory(t)
	store := memorydb.New(t.Context(), t.TempDir())
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	blocked, startBlocked := make(chan struct{}), make(chan struct{})
	reranked := make(chan struct{}, 1)
	endpoint := memoryProvider(t, blocked, startBlocked, reranked)
	httpAdapter := memoryhttp.New()
	t.Cleanup(httpAdapter.CloseIdleConnections)
	changes := live.New()
	service := memory.New(store, source, changes, httpAdapter, httpAdapter, providerConfig(endpoint.URL, "initial"))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancel()
		require.NoError(t, service.Close(ctx))
	})

	// Act by starting catch-up and waiting until embeddings are committed to the real index.
	service.Start(t.Context())
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		status, err := service.Status(t.Context(), false, mo.None[string]())
		require.NoError(c, err)
		require.Positive(c, status.Index.ChunksTotal)
		require.Zero(c, status.Index.EmbeddingsPending)
	}, 3*time.Second, 10*time.Millisecond)

	// Assert global search is hybrid but does not invoke reranking, while agent recall does.
	web, err := service.SearchHistory(t.Context(), globalSearch("needle", false))
	require.NoError(t, err)
	require.Equal(t, policy.ModeHybrid, web.Mode)
	require.NotEmpty(t, web.Hits)
	require.Contains(t, web.Hits[0].Snippet, "needle")
	require.Empty(t, reranked)
	caller := mcp.CallerContext{
		ConversationKey:     "orch-1",
		RootID:              "orch-1",
		RootProjectKey:      projectid.Key("", "/memory"),
		RootProjectExcluded: false,
		MaxScope:            policy.ScopeAll,
	}
	recall, err := service.Recall(t.Context(), caller, mcp.RecallRequest{
		Query:     "needle",
		Scope:     mo.None[policy.Scope](),
		BlockType: policy.BlockFilterAll,
		Role:      mo.None[string](),
		Since:     mo.None[time.Time](),
		Until:     mo.None[time.Time](),
		Limit:     0,
		Oneline:   false,
	})
	require.NoError(t, err)
	require.NotEmpty(t, recall.Hits)
	receive(t, reranked)

	// Act by committing a second settled turn and sending the actual dirty-ID wakeup.
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		const appendTurn = `INSERT INTO managed_attempts(owner,id,delivery,outcome)
 VALUES ('orch-1',2,'acknowledged','completed');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body,outcome) VALUES
 (4,'orch-1',2,'text','incremental','incremental phrase',NULL);
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms) VALUES ('orch-1','orch-1',4,95);`
		_, appendErr := tx.ExecContext(t.Context(), appendTurn)
		return appendErr
	}))
	changes.ExecutionCommitted("orch-1")
	// Assert both earlier embeddings and the new settled passage remain present in the incremental index.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		status, statusErr := service.Status(t.Context(), false, mo.None[string]())
		require.NoError(c, statusErr)
		require.Equal(c, 4, status.Index.ChunksTotal)
		require.Zero(c, status.Index.EmbeddingsPending)
	}, 3*time.Second, 10*time.Millisecond)

	// Act by switching models, then excluding the project while document embedding is in flight.
	service.ApplyConfig(providerConfig(endpoint.URL, "blocked"))
	receive(t, startBlocked)
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(t.Context(), "UPDATE projects SET memory_excluded=1")
		return writeErr
	}))
	service.PurgeProject(t.Context(), caller.RootProjectKey)
	receive(t, blocked)

	// Assert the old generation did not resurrect vectors or chunks; local find remains available.
	status, err := service.Status(t.Context(), false, mo.Some(caller.RootProjectKey))
	require.NoError(t, err)
	require.Zero(t, status.Index.ChunksTotal)
	require.True(t, status.Project.OrEmpty().Excluded)
	find, err := service.FindInConversation(t.Context(), webctrl.FindRequest{
		Query:     "needle",
		TaskID:    mo.Some("orch-1"),
		SessionID: mo.None[string](),
		Limit:     0,
		Offset:    0,
	})
	require.NoError(t, err)
	require.NotEmpty(t, find.Matches)
}

// TestRebuildCorruptIndex verifies pre-start recovery and exact access independent of memory.db.
func TestRebuildCorruptIndex(t *testing.T) {
	t.Parallel()
	// Arrange a corrupt derived file and a separate healthy durable history store.
	source, _ := memoryHistory(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "memory.db"), []byte("not a database"), 0o600))
	store := memorydb.New(t.Context(), dir)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	require.Error(t, store.StorageError())
	service := memory.New(store, source, nil, nil, nil, config.MemoryConfig{
		Enabled:    true,
		Embeddings: mo.None[config.MemoryEmbeddingsConfig](),
		Reranker:   mo.None[config.MemoryRerankerConfig](),
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancel()
		require.NoError(t, service.Close(ctx))
	})

	// Act and assert exact search bypasses even a corrupt index.
	result, err := service.SearchHistory(t.Context(), globalSearch("[needle]", true))
	require.NoError(t, err)
	require.Equal(t, policy.ModeExact, result.Mode)
	require.Len(t, result.Hits, 1)
	require.NotEmpty(t, result.Hits[0].MatchRanges)

	// Act by admitting a rebuild before Start.
	require.NoError(t, service.Rebuild(t.Context()))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		status, statusErr := service.Status(t.Context(), false, mo.None[string]())
		require.NoError(c, statusErr)
		require.False(c, status.Index.Rebuilding)
		require.Equal(c, 1, status.Index.RebuildDone)
		require.Positive(c, status.Index.ChunksTotal)
		require.True(c, status.Index.StorageError.IsNone())
	}, 3*time.Second, 10*time.Millisecond)

	// Assert the new index can serve ranked lexical retrieval.
	result, err = service.SearchHistory(t.Context(), globalSearch("needle", false))
	require.NoError(t, err)
	require.Equal(t, policy.ModeFullText, result.Mode)
	require.Len(t, result.Hits, 1)
}

// globalSearch selects all durable roots with the standard web options.
func globalSearch(query string, exact bool) webctrl.SearchRequest {
	return webctrl.SearchRequest{
		Query:            query,
		Scope:            policy.ScopeAll,
		TaskID:           mo.None[string](),
		SessionID:        mo.None[string](),
		ProjectKey:       mo.None[string](),
		IncludeArchived:  mo.None[bool](),
		IncludeSubagents: mo.None[bool](),
		BlockKind:        policy.BlockFilterAll,
		Period:           "all",
		Exact:            exact,
		Limit:            0,
	}
}

// memoryHistory seeds a real managed history with one settled attempt.
func memoryHistory(t *testing.T) (*inspection.Service, *sqlite.Service) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('orch-1',1,'/memory');
 INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES ('orch-1','role','Memory fixture');
 INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms,memory_excluded)
 VALUES (?1,'Memory','/memory',1,1,0);
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,1,'idle');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES ('orch-1',1,'acknowledged','completed');
 INSERT INTO managed_messages(owner,id,revision,body,pending) VALUES('orch-1',1,1,'Look up [needle] 😀',0);
 INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id) VALUES('orch-1',1,0,1,'user');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body,outcome) VALUES
 (1,'orch-1',1,'input_sent','user',NULL,NULL),(2,'orch-1',1,'text','answer','An answer',NULL),
 (3,'orch-1',1,'turn_finished','finish',NULL,'completed');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms) VALUES
 ('orch-1','orch-1',1,90),('orch-1','orch-1',2,91),('orch-1','orch-1',3,92);`
		_, err := tx.ExecContext(ctx, fixture, projectid.Key("", "/memory"))
		return err
	}))
	return inspection.New(db.Reader), db
}

// providerConfig uses distinct prefixes so interactive requests cannot be confused with documents.
func providerConfig(url, model string) config.MemoryConfig {
	return config.MemoryConfig{
		Enabled: true,
		Embeddings: mo.Some(config.MemoryEmbeddingsConfig{
			BaseURL:        url,
			Model:          model,
			APIKeyEnv:      mo.None[string](),
			QueryPrefix:    "query: ",
			DocumentPrefix: "document: ",
			Timeout:        2 * time.Second,
			MinScore:       config.DefaultMemoryMinScore,
		}),
		Reranker: mo.Some(config.MemoryRerankerConfig{
			BaseURL:   url,
			Model:     "reranker",
			APIKeyEnv: mo.None[string](),
			Timeout:   time.Second,
		}),
	}
}

// memoryProvider supplies aligned vectors and can block one model until the request is canceled.
func memoryProvider(t *testing.T, blocked, startBlocked chan<- struct{}, reranked chan<- struct{}) *httptest.Server {
	t.Helper()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/embeddings":
			var req struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Model == "blocked" && len(req.Input) != 0 && strings.HasPrefix(req.Input[0], "document: ") {
				close(startBlocked)
				<-r.Context().Done()
				close(blocked)
				return
			}
			var response struct {
				Data []map[string]any `json:"data"`
			}
			for i := range req.Input {
				response.Data = append(response.Data, map[string]any{"index": i, "embedding": []float64{1, 1}})
			}
			if err := json.MarshalWrite(w, response); err != nil {
				t.Error(err)
			}
		case "/rerank":
			if err := json.MarshalWrite(
				w,
				map[string]any{"results": []map[string]any{{"index": 0, "relevance_score": 1}}},
			); err != nil {
				t.Error(err)
			}
			select {
			case reranked <- struct{}{}:
			default:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(endpoint.Close)
	return endpoint
}

// receive waits for an explicit dispatch or cancellation signal.
func receive(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not signal")
	}
}

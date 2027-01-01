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
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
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
		TargetID:       mo.None[string](),
		ExcludeCurrent: false,
		Query:          "needle",
		Scope:          mo.None[policy.Scope](),
		BlockTypes:     nil,
		Subagent:       mo.None[string](),
		Since:          mo.None[time.Time](),
		Until:          mo.None[time.Time](),
		Limit:          0,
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

// TestMemoryIndexesNestedSettlement checks two incremental passes with a fresh or legacy index.
func TestMemoryIndexesNestedSettlement(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"fresh", "legacy"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a nested child that finishes while its delegated parent's first prompt is open.
			ctx := t.Context()
			source, db := memoryHistory(t)
			appendNestedMemoryHistory(t, db, `INSERT INTO orchestrators(id,initialized_at_ms) VALUES ('child-owner',1);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
 VALUES ('sf-1','orch-1','sf-1','worker','local','pi_rpc','owner','/memory','/memory','parent',
 'running',1,1,'h','1',4,100,100,'{}','{}'),('sf-2','child-owner','sf-1','worker','local','pi_rpc','owner',
 '/memory','/memory','child','idle',1,1,'h','1',4,101,101,'{}','{}');
 UPDATE orchestrators SET parent_session_id='sf-1' WHERE id='child-owner';
 INSERT INTO session_events VALUES
 ('sf-1',1,1,'turn_accepted','{"prompt":"parent prompt"}',100),
 ('sf-2',1,1,'turn_finished','{"outcome":"completed"}',101);
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES ('sf-2',1,'completed','nestedbeacon',101,1);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('orch-1','orch-1','sf-1',1),('orch-1','child-owner','sf-2',1);`)
			store := memorydb.New(ctx, t.TempDir())
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			service := memory.New(store, source, nil, nil, nil, config.MemoryConfig{})
			t.Cleanup(func() { require.NoError(t, service.Close(context.WithoutCancel(ctx))) })
			identity, err := source.ResolveConversationIdentity(ctx, "sf-1")
			require.NoError(t, err)
			c := identity.MustGet()
			var after memory.Watermark
			if name == "legacy" {
				// Arrange the previously committed turn-zero index and its persisted watermark.
				open, readErr := source.ReadDelegatedConversation(ctx, memory.ConversationRead{
					Key:         c.Key,
					After:       after,
					SettledOnly: false,
				})
				require.NoError(t, readErr)
				require.Len(t, open.Points, 1)
				point := open.Points[0]
				after.SourceCursor = point.Cursor
				require.NoError(t, store.UpsertConversationChunks(ctx, memory.ConversationChunks{
					Conversation: memory.IndexedConversation{
						Conversation: c,
						Watermark:    after,
						UpdatedAt:    point.CreatedAt,
					},
					FirstTurn: 0,
					Chunks: []memory.Chunk{{
						ID: 0, ConversationKey: c.Key, RootID: c.RootID, ProjectKey: c.ProjectKey,
						Turn: 0, Index: 0, AnchorCursor: point.Cursor, AnchorSlot: 0, Kind: policy.BlockOutcome,
						CreatedAt: point.CreatedAt, Text: "nestedbeacon", ContentHash: "legacy-hash",
					}},
				}))
			}

			// Act by indexing the parent before it settles.
			pending, err := memory.IndexConversationForTest(ctx, service, c, after)
			// Assert the open pass adds no passage or watermark and leaves any legacy row intact.
			require.NoError(t, err)
			require.Equal(t, after, pending)
			prior := nestedSettlementHits(t, store, c.Key)
			if name == "legacy" {
				require.Len(t, prior, 1)
				require.Zero(t, prior[0].Chunk.Turn)
			} else {
				require.Empty(t, prior)
			}

			// Act by committing the parent settlement and indexing from the prior watermark.
			appendNestedMemoryHistory(t, db, `INSERT INTO session_events VALUES
 ('sf-1',2,1,'turn_finished','{"outcome":"completed"}',102);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','orch-1','sf-1',2);
 UPDATE sessions SET status='idle',last_event_seq=2 WHERE id='sf-1';`)
			settled, err := memory.IndexConversationForTest(ctx, service, c, pending)
			// Assert that exactly one settlement is searchable in turn 1 and any legacy row was moved in place.
			require.NoError(t, err)
			require.Greater(t, settled.SourceCursor, pending.SourceCursor)
			require.EqualValues(t, 2, settled.EventSeq)
			hits := nestedSettlementHits(t, store, c.Key)
			require.Len(t, hits, 1)
			require.EqualValues(t, 1, hits[0].Chunk.Turn)
			if name == "legacy" {
				require.Equal(t, prior[0].Chunk.ID, hits[0].Chunk.ID)
			} else {
				verifyIdleParentSearch(t, source, db, store, c, settled)
			}
		})
	}
}

// verifyIdleParentSearch covers a child completing after its parent's final native event.
func verifyIdleParentSearch(
	t *testing.T,
	source *inspection.Service,
	db *sqlite.Service,
	store *memorydb.Service,
	c memory.Conversation,
	after memory.Watermark,
) {
	t.Helper()
	// Arrange a later child settlement while the parent's updated time remains unchanged.
	ctx := t.Context()
	appendNestedMemoryHistory(t, db, `INSERT INTO session_events VALUES
 ('sf-2',2,2,'turn_accepted','{"prompt":"follow up"}',103),
 ('sf-2',3,2,'turn_finished','{"outcome":"completed"}',104);
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES ('sf-2',2,'completed','latebeacon',104,1);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('orch-1','child-owner','sf-2',2),('orch-1','child-owner','sf-2',3);
 UPDATE sessions SET prompt_number=2,last_event_seq=3,updated_at_ms=104 WHERE id='sf-2';`)
	req := globalSearch("latebeacon", true)
	req.Scope, req.SessionID = policy.ScopeCurrent, mo.Some(c.Key)
	svc := literalService(t, source, store)
	// Act before catch-up with and without a usable index.
	fallback, err := literalService(t, source, nil).SearchHistory(ctx, req)
	require.NoError(t, err)
	lagging, err := svc.SearchHistory(ctx, req)
	// Assert the independent point belongs to the settled parent turn.
	require.NoError(t, err)
	require.Len(t, fallback.Hits, 1)
	require.EqualValues(t, 1, fallback.Hits[0].TurnOrdinal)
	require.Equal(t, fallback, lagging)
	// Act after catch-up and an idle release of the child handle.
	next, err := memory.IndexConversationForTest(ctx, svc, c, after)
	require.NoError(t, err)
	require.Greater(t, next.SourceCursor, after.SourceCursor)
	appendNestedMemoryHistory(t, db, `INSERT INTO session_events VALUES ('sf-2',4,2,'session_suspended','{}',105);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','child-owner','sf-2',4);
 UPDATE sessions SET last_event_seq=4 WHERE id='sf-2';`)
	eligible, err := source.ResolveEligibleConversations(ctx, memory.HistoryFilter{
		Scope:             policy.ScopeCurrent,
		RootID:            c.RootID,
		ConversationKey:   mo.Some(c.Key),
		ProjectKey:        "",
		GroupFilter:       projectgroup.Filter{},
		IncludeArchived:   true,
		IncludeDelegated:  true,
		IncludeWatermarks: true,
	})
	// Assert there is no further parent lag to replay.
	require.NoError(t, err)
	require.Equal(t, next, eligible.Watermarks[c.Key])
	// Act after the idle child suspension.
	caughtUp, err := svc.SearchHistory(ctx, req)
	// Assert indexed results still match durable replay.
	require.NoError(t, err)
	require.Equal(t, fallback, caughtUp)
}

// appendNestedMemoryHistory commits a timeline step before the next indexing pass.
func appendNestedMemoryHistory(t *testing.T, db *sqlite.Service, statement string) {
	t.Helper()
	ctx := t.Context()
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement)
		return err
	}))
}

// nestedSettlementHits searches only the indexed parent, not the nested child's own conversation.
func nestedSettlementHits(t *testing.T, store *memorydb.Service, key string) []memory.LexicalMatch {
	t.Helper()
	blocks, err := policy.ParseSearchBlockSet([]policy.BlockFilter{policy.BlockFilterConversation})
	require.NoError(t, err)
	hits, err := store.SearchFTS(t.Context(), memory.FTSQuery{
		Filter: memory.ChunkFilter{
			ConversationKeys: []string{key},
			Blocks:           blocks,
			Since:            mo.None[time.Time](),
			Until:            mo.None[time.Time](),
		},
		Terms:      []string{"nestedbeacon"},
		ProseLimit: 10,
		ToolLimit:  0,
	})
	require.NoError(t, err)
	return hits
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
		GroupFilter:      projectgroup.Filter{},
		IncludeArchived:  mo.None[bool](),
		IncludeSubagents: mo.None[bool](),
		BlockKinds:       nil,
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
			MinScore:  mo.None[float64](),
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

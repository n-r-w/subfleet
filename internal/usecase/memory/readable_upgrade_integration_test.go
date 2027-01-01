//go:build integration

package memory_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/memorydb"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// TestReadableToolArgumentUpgrade replays a migrated managed transcript against the existing derived index.
func TestReadableToolArgumentUpgrade(t *testing.T) {
	t.Parallel()
	// Arrange settled durable history and its v3 index with prose, a JSON marker, and a readable child.
	const root, child, prose, fingerprint = "orch-1", "sf-1", "An answer", "retained-model"
	const oldMarker, newMarker = "lookup\n{\"arg\":\"needle\"}", "lookup\narg: needle"
	ctx := t.Context()
	source, db := memoryHistory(t)
	appendNestedMemoryHistory(
		t,
		db,
		`INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool,tool_args)
 VALUES (4,'orch-1',1,'tool_call','lookup','lookup','lookup','{"arg":"needle"}');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms) VALUES ('orch-1','orch-1',4,93);`,
	)
	dir := t.TempDir()
	seedReadableArgumentIndex(t, 3, dir, prose, oldMarker, fingerprint)

	// Act by opening the v3 file through the normal migration runner.
	store := memorydb.New(ctx, dir)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	require.NoError(t, store.StorageError())

	// Assert both watermarks reset before catch-up.
	indexed, err := store.ListIndexedConversations(ctx)
	require.NoError(t, err)
	require.Len(t, indexed, 2)
	require.Equal(t, root, indexed[0].Conversation.Key)
	require.Zero(t, indexed[0].Watermark)
	require.Equal(t, child, indexed[1].Conversation.Key)
	require.Zero(t, indexed[1].Watermark)

	// Act with the real indexer, using the migrated watermark from durable storage.
	service := memory.New(store, source, nil, nil, nil, config.MemoryConfig{})
	t.Cleanup(func() { require.NoError(t, service.Close(context.WithoutCancel(ctx))) })
	watermark, err := memory.IndexConversationForTest(ctx, service, indexed[0].Conversation, indexed[0].Watermark)
	require.NoError(t, err)
	require.EqualValues(t, 4, watermark.SourceCursor)

	// Assert lexical reads see the new marker, the child kept its chunk, and no new vector was needed for the prose.
	blocks, err := policy.ParseSearchBlockSet([]policy.BlockFilter{policy.BlockFilterToolCall})
	require.NoError(t, err)
	hits, err := store.SearchFTS(ctx, memory.FTSQuery{
		Filter: memory.ChunkFilter{
			ConversationKeys: []string{root, child},
			Blocks:           blocks,
			Since:            mo.None[time.Time](),
			Until:            mo.None[time.Time](),
		},
		Terms:      []string{"needle"},
		ProseLimit: 10,
		ToolLimit:  0,
	})
	require.NoError(t, err)
	textByConversation := make(map[string]string, len(hits))
	for _, hit := range hits {
		textByConversation[hit.Chunk.ConversationKey] = hit.Chunk.Text
	}
	require.Len(t, hits, 2)
	require.Equal(t, map[string]string{root: newMarker, child: "read\narg: needle"}, textByConversation)
	vectors, err := store.LoadConversationVectors(ctx, root, fingerprint)
	require.NoError(t, err)
	require.Len(t, vectors, 1)
	require.EqualValues(t, 1, vectors[0].Chunk.ID)
	require.Equal(t, prose, vectors[0].Chunk.Text)
	require.Equal(t, []float32{1, 0}, vectors[0].Vector)
}

// TestExactUpgrade ignores stale derived rows before and after the first catch-up.
func TestExactUpgrade(t *testing.T) {
	t.Parallel()
	// Arrange an index claiming progress beyond the durable answer.
	ctx := t.Context()
	source, _ := memoryHistory(t)
	dir := t.TempDir()
	seedReadableArgumentIndex(t, 4, dir, "obsolete answer", "lookup", "retained-model")
	store := memorydb.New(ctx, dir)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	service := memory.New(store, source, nil, nil, nil, literalConfig())
	t.Cleanup(func() { require.NoError(t, service.Close(context.WithoutCancel(ctx))) })
	indexed, err := store.ListIndexedConversations(ctx)
	require.NoError(t, err)
	require.Len(t, indexed, 2)
	// Act before reindexing.
	req := globalSearch("answer", true)
	before, err := service.SearchHistory(ctx, req)
	// Assert the reset prevents stale text from surfacing.
	require.NoError(t, err)
	require.Len(t, before.Hits, 1)
	require.Equal(t, "An answer", before.Hits[0].Snippet)
	// Act after the incremental indexer consumes the migrated watermark.
	_, err = memory.IndexConversationForTest(ctx, service, indexed[0].Conversation, indexed[0].Watermark)
	require.NoError(t, err)
	after, err := service.SearchHistory(ctx, req)
	// Assert both paths agree.
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// literalConfig enables local search without providers.
func literalConfig() config.MemoryConfig {
	return config.MemoryConfig{
		Enabled:    true,
		Embeddings: mo.None[config.MemoryEmbeddingsConfig](),
		Reranker:   mo.None[config.MemoryRerankerConfig](),
	}
}

// seedReadableArgumentIndex applies the original migrations and writes representative derived records.
func seedReadableArgumentIndex(t *testing.T, version int64, dir, prose, oldMarker, fingerprint string) {
	t.Helper()
	ctx := t.Context()
	raw, err := sql.Open("sqlite", filepath.Join(dir, "memory.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, raw.Close()) })
	migrations := os.DirFS("../../repository/memorydb/migrations")
	provider, err := goose.NewProvider(goose.DialectSQLite3, raw, migrations, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, version)
	require.NoError(t, err)
	project := projectid.Key("", "/memory")
	_, err = raw.ExecContext(ctx, `INSERT INTO memory_conversations(conversation_key, kind, root_task_id, parent_id,
 project_key, last_source_cursor, last_event_seq, updated_at_ms)
 VALUES ('orch-1','managed_chat','orch-1',NULL,?1,4,8,100),('sf-1','subagent','orch-1','orch-1',?1,15,9,100);
 INSERT INTO memory_chunks(id, conversation_key, root_task_id, project_key, turn_ordinal, chunk_index,
 anchor_cursor, anchor_slot, block_kind, created_at_ms, text, content_hash)
 VALUES (1,'orch-1','orch-1',?1,1,0,2,0,'assistant',91,?2,?3),
 (2,'orch-1','orch-1',?1,1,0,4,0,'tool_call',93,?4,'old-marker'),
 (3,'sf-1','orch-1',?1,1,0,15,0,'tool_call',99,'read' || char(10) || 'arg: needle','child-marker');
 INSERT INTO memory_embeddings(chunk_id,fingerprint,dims,vector,created_at_ms)
 VALUES (1,?5,2,X'0000803F00000000',100);`,
		project, prose, fmt.Sprintf("%x", sha256.Sum256([]byte(prose))), oldMarker, fingerprint,
	)
	require.NoError(t, err)
	require.NoError(t, raw.Close())
}

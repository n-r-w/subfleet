//go:build integration

package memorydb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// TestPoolSettings checks the behavior of actual SQLite writer and reader connections.
func TestPoolSettings(t *testing.T) {
	t.Parallel()
	// Arrange a path that needs URI escaping and an existing empty index.
	dir := filepath.Join(t.TempDir(), "state #1")
	s := openTestStore(t, dir)
	require.NoError(t, s.StorageError())
	// Act by reading SQLite's effective settings.
	var journal string
	var timeout, synchronous, foreignKeys, queryOnly int
	require.NoError(t, s.writer.QueryRowContext(t.Context(), `PRAGMA journal_mode`).Scan(&journal))
	require.NoError(t, s.writer.QueryRowContext(t.Context(), `PRAGMA synchronous`).Scan(&synchronous))
	require.NoError(t, s.reader.QueryRowContext(t.Context(), `PRAGMA query_only`).Scan(&queryOnly))
	require.NoError(t, s.reader.QueryRowContext(t.Context(), `PRAGMA foreign_keys`).Scan(&foreignKeys))
	require.NoError(t, s.reader.QueryRowContext(t.Context(), `PRAGMA busy_timeout`).Scan(&timeout))
	// Assert WAL and NORMAL, query-only readers, enforced foreign keys and configured pool limits.
	require.Equal(t, "wal", journal)
	require.Equal(t, 1, synchronous)
	require.Equal(t, 1, queryOnly)
	require.Equal(t, 1, foreignKeys)
	require.Equal(t, 5000, timeout)
	require.Equal(t, 1, s.writer.Stats().MaxOpenConnections)
	require.Equal(t, 4, s.reader.Stats().MaxOpenConnections)
	// Act by closing the pools and issuing a read, then reopen the same files.
	require.NoError(t, s.Close())
	_, err := s.StatusCounts(t.Context(), mo.None[string](), "")
	fresh := openTestStore(t, dir)
	// Assert closure is reported and the existing schema can be opened again.
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.NoError(t, fresh.StorageError())
}

// TestMigrationFailure checks that a mismatched derived schema stays disposable and recoverable.
func TestMigrationFailure(t *testing.T) {
	t.Parallel()
	// Arrange a valid SQLite file with part of the schema but no Goose version.
	dir := t.TempDir()
	db, err := sql.Open(driverName, filepath.Join(dir, databaseFile))
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE memory_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	// Act by opening the file and trying to write despite failure to apply the initial migration.
	s := openTestStore(t, dir)
	migrationErr := s.StorageError()
	writeErr := s.DeleteByRoots(t.Context(), []string{"orch-1"})
	// Assert SQLite's migration failure is exposed on both surfaces.
	require.ErrorAs(t, migrationErr, new(*sqlite.Error))
	require.ErrorIs(t, writeErr, migrationErr)
	// Act by removing and recreating the incompatible file through the same Service.
	require.NoError(t, s.Recreate(t.Context()))
	// Assert the store accepts writes again.
	require.NoError(t, s.SetActiveEmbeddingFingerprint(t.Context(), testFingerprint))
	// Act by reopening a database marked as having a newer derived schema.
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO goose_db_version(version_id, is_applied) VALUES (99, 1)`)
	require.NoError(t, err)
	require.NoError(t, s.Close())
	s = openTestStore(t, dir)
	// Assert the incompatible schema is reported and an explicit recreate recovers.
	require.ErrorContains(t, s.StorageError(), "unsupported derived index schema version 99")
	require.NoError(t, s.Recreate(t.Context()))
	require.NoError(t, s.StorageError())
}

// TestObstructedIndexPath checks errors creating the state directory and removing an obstructed index.
func TestObstructedIndexPath(t *testing.T) {
	t.Parallel()
	// Arrange a regular file blocking state-directory creation and a nonempty directory at another index path.
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("state"), 0o600))
	badState := filepath.Join(blocker, "state")
	dbDir := filepath.Join(dir, databaseFile)
	require.NoError(t, os.Mkdir(dbDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dbDir, "keep"), []byte("keep"), 0o600))
	// Act by opening both and trying to recreate the obstructed index.
	missingDir := openTestStore(t, badState)
	obstructed := openTestStore(t, dir)
	removeErr := obstructed.Recreate(t.Context())
	// Assert both failures preserve the filesystem cause without removing unrelated contents.
	require.ErrorAs(t, missingDir.StorageError(), new(*os.PathError))
	require.ErrorAs(t, removeErr, new(*os.PathError))
	require.ErrorIs(t, obstructed.StorageError(), removeErr)
	require.FileExists(t, filepath.Join(dbDir, "keep"))
}

// TestUnavailableIndexReads checks that missing schema is an error, never an empty-result response.
func TestUnavailableIndexReads(t *testing.T) {
	t.Parallel()
	// Arrange a real index and damage the schema after the pools open.
	s := openTestStore(t, t.TempDir())
	require.NoError(t, s.StorageError())
	_, err := s.writer.ExecContext(t.Context(), `DROP TABLE memory_conversations;
 DROP TABLE memory_chunks; DROP TABLE memory_embeddings; DROP TABLE memory_meta; DROP TABLE memory_chunks_fts;`)
	require.NoError(t, err)
	f := filterFor("orch-1")
	ctx := t.Context()
	// Act by invoking the publicly consumed methods on the damaged index.
	_, countsErr := s.StatusCounts(ctx, mo.None[string](), testFingerprint)
	_, conversationsErr := s.ListIndexedConversations(ctx)
	_, fingerprintErr := s.ActiveEmbeddingFingerprint(ctx)
	_, backlogErr := s.NextUnembeddedBatch(ctx, testFingerprint, nil, 1)
	_, lexicalErr := s.SearchFTS(ctx, memory.FTSQuery{
		Filter:     f,
		Terms:      []string{"x"},
		ProseLimit: 1,
		ToolLimit:  0,
	})
	_, vectorsErr := s.LoadConversationVectors(ctx, "orch-1", testFingerprint)
	vectorScanErr := s.ScanVectors(ctx, f, testFingerprint, func(memory.VectorChunk) error { return nil })
	rootsErr := s.DeleteByRoots(ctx, []string{"orch-1"})
	projectErr := s.DeleteByProject(ctx, "p")
	activateErr := s.SetActiveEmbeddingFingerprint(ctx, testFingerprint)
	clearErr := s.ClearMismatchedEmbeddings(ctx, testFingerprint)
	upsertErr := s.UpsertConversationChunks(ctx, memory.ConversationChunks{
		Conversation: indexed("orch-1", "orch-1", "p"),
		FirstTurn:    1,
		Chunks:       nil,
	})
	saveErr := s.SaveEmbeddings(ctx, testFingerprint, []memory.ChunkEmbedding{embedding(memory.Chunk{})})
	// Assert SQLite's diagnosis survives each adapter path.
	for _, operationErr := range []error{
		countsErr, conversationsErr, fingerprintErr, backlogErr, lexicalErr, vectorsErr, vectorScanErr,
		rootsErr, projectErr, activateErr, clearErr, upsertErr, saveErr,
	} {
		require.ErrorAs(t, operationErr, new(*sqlite.Error))
	}
}

// TestMalformedIndexRows checks invalid stored SQLite values do not produce plausible-looking results.
func TestMalformedIndexRows(t *testing.T) {
	t.Parallel()
	// Arrange a real index with previously valid watermarks and passages, then damage their stored values.
	s := openTestStore(t, t.TempDir())
	c := indexed("orch-1", "orch-1", "p")
	upsert(t, s, c, 1, passage(c, 1, 1, domain.BlockAssistant, "initial"))
	_, err := s.writer.ExecContext(t.Context(), `UPDATE memory_conversations SET updated_at_ms = 'bad';
 UPDATE memory_chunks SET anchor_cursor = 'bad';`)
	require.NoError(t, err)
	// Act by reading the damaged rows and reconciling the affected turn.
	_, conversationsErr := s.ListIndexedConversations(t.Context())
	_, chunksErr := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 1)
	reconcileErr := s.UpsertConversationChunks(t.Context(), memory.ConversationChunks{
		Conversation: c,
		FirstTurn:    1,
		Chunks:       nil,
	})
	// Assert invalid persisted values fail rather than silently dropping data or manufacturing a watermark.
	require.Error(t, conversationsErr)
	require.Error(t, chunksErr)
	require.Error(t, reconcileErr)
	// Act by dropping the unreadable chunk table while retaining the conversation.
	_, err = s.writer.ExecContext(t.Context(), `DROP TABLE memory_chunks`)
	require.NoError(t, err)
	reconcileErr = s.UpsertConversationChunks(t.Context(), memory.ConversationChunks{
		Conversation: c,
		FirstTurn:    1,
		Chunks:       nil,
	})
	// Assert the incomplete schema is still reported as a SQLite failure.
	require.ErrorAs(t, reconcileErr, new(*sqlite.Error))
}

// TestMalformedEmbeddings checks failed scans never present partial decoded results.
func TestMalformedEmbeddings(t *testing.T) {
	t.Parallel()
	// Arrange an embedding from a real indexing batch and corrupt its recorded dimension.
	s := openTestStore(t, t.TempDir())
	c := indexed("orch-1", "orch-1", "p")
	upsert(t, s, c, 1, passage(c, 1, 1, domain.BlockAssistant, "vector"))
	pending, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 1)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.NoError(t, s.SaveEmbeddings(t.Context(), testFingerprint, []memory.ChunkEmbedding{embedding(pending[0])}))
	_, err = s.writer.ExecContext(t.Context(), `UPDATE memory_embeddings SET dims = 3`)
	require.NoError(t, err)
	// Act by reading the corrupted data and checking request cancellation for the writer.
	vectors, readErr := s.LoadConversationVectors(t.Context(), c.Conversation.Key, testFingerprint)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cancelErr := s.SetActiveEmbeddingFingerprint(ctx, testFingerprint)
	// Assert no invalid vector is made available, and cancellation remains distinguishable.
	require.Error(t, readErr)
	require.Empty(t, vectors)
	require.ErrorIs(t, cancelErr, context.Canceled)
}

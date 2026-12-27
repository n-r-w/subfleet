package memorydb

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// Stored conversation and metadata keys follow the derived schema.
const (
	managedChatKind = "managed_chat"
	subagentKind    = "subagent"
	fingerprintKey  = "active_embedding_fingerprint"
)

// UpsertConversationChunks reconciles the complete affected turn range and commits its watermark.
func (s *Service) UpsertConversationChunks(ctx context.Context, batch memory.ConversationChunks) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		c := batch.Conversation.Conversation
		kind := managedChatKind
		if c.Key != c.RootID {
			kind = subagentKind
		}
		// New children need the conversation row before inserts; publish its watermark last.
		const insert = `INSERT INTO memory_conversations(conversation_key, kind, root_task_id, project_key, updated_at_ms)
VALUES (?, ?, ?, ?, ?) ON CONFLICT(conversation_key) DO NOTHING`
		if _, err := tx.ExecContext(
			ctx,
			insert,
			c.Key,
			kind,
			c.RootID,
			c.ProjectKey,
			batch.Conversation.UpdatedAt.UnixMilli(),
		); err != nil {
			return fmt.Errorf("insert indexed conversation %q: %w", c.Key, err)
		}
		if err := reconcileChunks(ctx, tx, batch); err != nil {
			return err
		}
		const update = `UPDATE memory_conversations SET kind = ?, root_task_id = ?, parent_id = ?,
local_session_id = ?, project_key = ?, role = ?,
last_source_cursor = ?, last_event_seq = ?, updated_at_ms = ? WHERE conversation_key = ?`
		if _, err := tx.ExecContext(
			ctx,
			update,
			kind,
			c.RootID,
			c.ParentID,
			c.LocalSessionID,
			c.ProjectKey,
			c.Role,
			batch.Conversation.Watermark.SourceCursor,
			batch.Conversation.Watermark.EventSeq,
			batch.Conversation.UpdatedAt.UnixMilli(),
			c.Key,
		); err != nil {
			return fmt.Errorf("update index watermark for %q: %w", c.Key, err)
		}
		return nil
	})
}

// chunkKey identifies a logical passage within one indexed conversation.
type chunkKey struct {
	// cursor and slot identify the visible anchor.
	cursor int64
	// slot disambiguates blocks sharing the same cursor.
	slot int
	// kind distinguishes blocks attached to the same anchor.
	kind domain.BlockKind
	// index is the passage ordinal within the logical block.
	index int
}

// keyOf maps a passage to its identity, independent of the derived row ID.
func keyOf(c *memory.Chunk) chunkKey {
	return chunkKey{
		cursor: c.AnchorCursor,
		slot:   c.AnchorSlot,
		kind:   c.Kind,
		index:  c.Index,
	}
}

// storedChunk holds the row identity, content hash, and turn already stored for a passage.
type storedChunk struct {
	// id is the stable row identity used by both FTS and embeddings.
	id int64
	// hash fingerprints the stored text.
	hash string
	// turn identifies the stored turn for replacement and deletion decisions.
	turn int64
}

// existingChunks loads conversation-wide identities because replay may move passages across turns.
func existingChunks(
	ctx context.Context,
	tx *sql.Tx,
	key string,
) (_ map[chunkKey]storedChunk, err error) {
	const query = `SELECT anchor_cursor, anchor_slot, block_kind, chunk_index, id, content_hash, turn_ordinal
FROM memory_chunks WHERE conversation_key = ?`
	rows, err := tx.QueryContext(ctx, query, key)
	if err != nil {
		return nil, fmt.Errorf("read indexed chunks: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	chunks := make(map[chunkKey]storedChunk)
	for rows.Next() {
		var k chunkKey
		var c storedChunk
		if err = rows.Scan(&k.cursor, &k.slot, &k.kind, &k.index, &c.id, &c.hash, &c.turn); err != nil {
			return nil, fmt.Errorf("scan indexed chunk: %w", err)
		}
		chunks[k] = c
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate indexed chunks: %w", err)
	}
	return chunks, nil
}

// reconcileChunks retains unchanged row IDs and vectors and removes passages absent from the batch.
func reconcileChunks(ctx context.Context, tx *sql.Tx, batch memory.ConversationChunks) error {
	c := batch.Conversation.Conversation
	byKey, err := existingChunks(ctx, tx, c.Key)
	if err != nil {
		return err
	}
	// Only the replayed turn range is authoritative for deletions.
	obsolete := make(map[chunkKey]int64)
	for key, chunk := range byKey {
		if chunk.turn >= batch.FirstTurn {
			obsolete[key] = chunk.id
		}
	}
	for i := range batch.Chunks {
		chunk := &batch.Chunks[i]
		key := keyOf(chunk)
		prior, found := byKey[key]
		if !found {
			const insert = `INSERT INTO memory_chunks(conversation_key, root_task_id, project_key, turn_ordinal, chunk_index,
anchor_cursor, anchor_slot, block_kind, created_at_ms, text, content_hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
			if _, err = tx.ExecContext(
				ctx,
				insert,
				c.Key,
				c.RootID,
				c.ProjectKey,
				chunk.Turn,
				chunk.Index,
				chunk.AnchorCursor,
				chunk.AnchorSlot,
				chunk.Kind,
				chunk.CreatedAt.UnixMilli(),
				chunk.Text,
				chunk.ContentHash,
			); err != nil {
				return fmt.Errorf("insert indexed chunk: %w", err)
			}
			continue
		}
		delete(obsolete, key)
		if prior.hash != chunk.ContentHash {
			if replaceErr := replaceChunk(ctx, tx, c, prior.id, chunk); replaceErr != nil {
				return replaceErr
			}
		} else if prior.turn != chunk.Turn {
			if moveErr := moveChunk(ctx, tx, c, prior.id, chunk); moveErr != nil {
				return moveErr
			}
		}
	}
	for _, id := range obsolete {
		const remove = `DELETE FROM memory_chunks WHERE id = ?`
		if _, err = tx.ExecContext(ctx, remove, id); err != nil {
			return fmt.Errorf("remove obsolete chunk %d: %w", id, err)
		}
	}
	return nil
}

// updateChunkMetadata is the assignment list shared by passage moves and replacements.
const updateChunkMetadata = `UPDATE memory_chunks
SET root_task_id = ?, project_key = ?, turn_ordinal = ?, created_at_ms = ?`

// moveChunk updates the passage's turn and metadata without invalidating its vector.
func moveChunk(ctx context.Context, tx *sql.Tx, c memory.Conversation, id int64, chunk *memory.Chunk) error {
	const update = updateChunkMetadata + ` WHERE id = ?`
	if _, err := tx.ExecContext(
		ctx,
		update,
		c.RootID,
		c.ProjectKey,
		chunk.Turn,
		chunk.CreatedAt.UnixMilli(),
		id,
	); err != nil {
		return fmt.Errorf("move indexed chunk %d: %w", id, err)
	}
	return nil
}

// replaceChunk invalidates the old vector and updates its passage in the same transaction.
func replaceChunk(ctx context.Context, tx *sql.Tx, c memory.Conversation, id int64, chunk *memory.Chunk) error {
	const remove = `DELETE FROM memory_embeddings WHERE chunk_id = ?`
	if _, err := tx.ExecContext(ctx, remove, id); err != nil {
		return fmt.Errorf("invalidate embedding for chunk %d: %w", id, err)
	}
	const update = updateChunkMetadata + `, text = ?, content_hash = ? WHERE id = ?`
	if _, err := tx.ExecContext(
		ctx,
		update,
		c.RootID,
		c.ProjectKey,
		chunk.Turn,
		chunk.CreatedAt.UnixMilli(),
		chunk.Text,
		chunk.ContentHash,
		id,
	); err != nil {
		return fmt.Errorf("replace indexed chunk %d: %w", id, err)
	}
	return nil
}

// DeleteByRoots purges each indexed conversation and its dependent passages for the chosen roots.
func (s *Service) DeleteByRoots(ctx context.Context, rootIDs []string) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		roots, err := json.Marshal(rootIDs)
		if err != nil {
			return fmt.Errorf("encode roots to purge: %w", err)
		}
		const query = `DELETE FROM memory_conversations WHERE root_task_id IN (SELECT value FROM json_each(?))`
		if _, err = tx.ExecContext(ctx, query, string(roots)); err != nil {
			return fmt.Errorf("purge indexed roots: %w", err)
		}
		return nil
	})
}

// DeleteByProject purges all indexed conversations for the project and their dependent passages.
func (s *Service) DeleteByProject(ctx context.Context, projectKey string) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		const query = `DELETE FROM memory_conversations WHERE project_key = ?`
		if _, err := tx.ExecContext(ctx, query, projectKey); err != nil {
			return fmt.Errorf("purge indexed project %q: %w", projectKey, err)
		}
		return nil
	})
}

// SetActiveEmbeddingFingerprint persists the fingerprint used for index catch-up.
func (s *Service) SetActiveEmbeddingFingerprint(ctx context.Context, fingerprint string) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		const query = `INSERT INTO memory_meta(key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`
		if _, err := tx.ExecContext(ctx, query, fingerprintKey, fingerprint); err != nil {
			return fmt.Errorf("set active embedding fingerprint: %w", err)
		}
		return nil
	})
}

// ClearMismatchedEmbeddings removes vectors from other models, settings, or non-prose passages.
func (s *Service) ClearMismatchedEmbeddings(ctx context.Context, fingerprint string) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		const query = `DELETE FROM memory_embeddings
 WHERE fingerprint != ?
 OR chunk_id IN (SELECT id FROM memory_chunks WHERE block_kind NOT IN (` + proseKindValues + `))`
		if _, err := tx.ExecContext(ctx, query, fingerprint); err != nil {
			return fmt.Errorf("clear incompatible embeddings: %w", err)
		}
		return nil
	})
}

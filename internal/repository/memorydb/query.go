package memorydb

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"
	"github.com/samber/mo/option"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// LoadBlockPassages reads only the blocks selected for display.
func (s *Service) LoadBlockPassages(ctx context.Context, ids []int64) (_ map[int64][]string, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if poolErr := s.poolError(); poolErr != nil {
		return nil, poolErr
	}
	keys, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode selected passage IDs: %w", err)
	}
	const query = `SELECT hit.id, c.text
 FROM memory_chunks hit JOIN memory_chunks c
 ON c.conversation_key = hit.conversation_key AND c.turn_ordinal = hit.turn_ordinal
 AND c.anchor_cursor = hit.anchor_cursor AND c.anchor_slot = hit.anchor_slot AND c.block_kind = hit.block_kind
 WHERE hit.id IN (SELECT value FROM json_each(?))
 ORDER BY hit.id, c.chunk_index`
	rows, err := s.reader.QueryContext(ctx, query, string(keys))
	if err != nil {
		return nil, fmt.Errorf("load selected memory blocks: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	blocks := make(map[int64][]string, len(ids))
	for rows.Next() {
		var id int64
		var text string
		if err = rows.Scan(&id, &text); err != nil {
			return nil, fmt.Errorf("read selected memory passage: %w", err)
		}
		blocks[id] = append(blocks[id], text)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate selected memory blocks: %w", err)
	}
	return blocks, nil
}

// Shared chunk projections and filters use the c alias in their enclosing queries.
const (
	chunkColumns = `c.id, c.conversation_key, c.root_task_id, c.project_key, c.turn_ordinal, c.chunk_index,
 c.anchor_cursor, c.anchor_slot, c.block_kind, c.created_at_ms, c.text, c.content_hash`
	scopedChunks = `c.conversation_key IN (SELECT value FROM json_each(:keys))
 AND (:since IS NULL OR c.created_at_ms >= :since) AND (:until IS NULL OR c.created_at_ms <= :until)`
	kindClause        = `c.block_kind IN (SELECT value FROM json_each(:kinds))`
	proseKindValues   = `'user', 'assistant', 'outcome'`
	proseKindClause   = `c.block_kind IN (` + proseKindValues + `)`
	conversationOrder = `c.turn_ordinal, c.anchor_cursor, c.anchor_slot, c.chunk_index, c.id`
	chunkColumnCount  = 12
)

// proseKinds lists the conversation passage kinds assigned to the primary lexical pool and semantic embeddings.
func proseKinds() []domain.BlockKind {
	return []domain.BlockKind{domain.BlockUser, domain.BlockAssistant, domain.BlockOutcome}
}

// auxiliaryKinds lists the non-prose reasoning and tool passage kinds assigned to the secondary lexical pool.
func auxiliaryKinds() []domain.BlockKind {
	return []domain.BlockKind{domain.BlockThinking, domain.BlockToolCall, domain.BlockToolOutput}
}

// selectedKinds translates multi-category selection through the domain matcher.
func selectedKinds(filter domain.BlockSet) []domain.BlockKind {
	var kinds []domain.BlockKind
	for _, group := range [][]domain.BlockKind{proseKinds(), auxiliaryKinds()} {
		for _, kind := range group {
			if filter.Matches(kind) {
				kinds = append(kinds, kind)
			}
		}
	}
	return kinds
}

// selectedProseKinds returns the embeddable prose kinds admitted by filter.
func selectedProseKinds(filter domain.BlockSet) []domain.BlockKind {
	var kinds []domain.BlockKind
	for _, kind := range proseKinds() {
		if filter.Matches(kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// selectedAuxiliaryKinds returns the non-prose reasoning and tool kinds admitted by filter.
func selectedAuxiliaryKinds(filter domain.BlockSet) []domain.BlockKind {
	var kinds []domain.BlockKind
	for _, kind := range auxiliaryKinds() {
		if filter.Matches(kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// scopeArgs binds eligible keys with one parameter regardless of the corpus size.
func scopeArgs(filter memory.ChunkFilter) ([]any, error) {
	keys, err := json.Marshal(filter.ConversationKeys)
	if err != nil {
		return nil, fmt.Errorf("encode eligible index conversations: %w", err)
	}
	untilMillis := option.Map(time.Time.UnixMilli)
	return []any{
		sql.Named("keys", string(keys)),
		sql.Named("since", option.Map(sinceMillis)(filter.Since)),
		sql.Named("until", untilMillis(filter.Until)),
	}, nil
}

// sinceMillis rounds an inclusive lower bound up to the first eligible stored millisecond.
func sinceMillis(t time.Time) int64 {
	ms := t.UnixMilli()
	if t.Nanosecond()%int(time.Millisecond) != 0 {
		return ms + 1
	}
	return ms
}

// scanChunk reads the shared projection and any trailing columns of the current row.
func scanChunk(scan func(...any) error, extra ...any) (memory.Chunk, error) {
	var c memory.Chunk
	var createdAt int64
	fields := make([]any, 0, chunkColumnCount+len(extra))
	fields = append(fields,
		&c.ID, &c.ConversationKey, &c.RootID, &c.ProjectKey, &c.Turn, &c.Index,
		&c.AnchorCursor, &c.AnchorSlot, &c.Kind, &createdAt, &c.Text, &c.ContentHash,
	)
	if err := scan(append(fields, extra...)...); err != nil {
		return memory.Chunk{}, fmt.Errorf("scan indexed chunk: %w", err)
	}
	c.CreatedAt = time.UnixMilli(createdAt).UTC()
	return c, nil
}

// ListIndexedConversations returns persisted conversation identities and committed watermarks.
func (s *Service) ListIndexedConversations(ctx context.Context) (_ []memory.IndexedConversation, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if poolErr := s.poolError(); poolErr != nil {
		return nil, poolErr
	}
	const query = `SELECT conversation_key, root_task_id, project_key, parent_id, local_session_id, role,
 last_source_cursor, last_event_seq, updated_at_ms FROM memory_conversations ORDER BY conversation_key`
	rows, err := s.reader.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query indexed conversations: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var result []memory.IndexedConversation
	for rows.Next() {
		var entry memory.IndexedConversation
		var updatedAt int64
		c := &entry.Conversation
		if err = rows.Scan(&c.Key, &c.RootID, &c.ProjectKey, &c.ParentID, &c.LocalSessionID, &c.Role,
			&entry.Watermark.SourceCursor, &entry.Watermark.EventSeq, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan indexed conversation: %w", err)
		}
		entry.UpdatedAt = time.UnixMilli(updatedAt).UTC()
		result = append(result, entry)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate indexed conversations: %w", err)
	}
	return result, nil
}

// statusCountsQuery builds index-backed count SQL for the requested project and fingerprint scope.
func statusCountsQuery(projectKey mo.Option[string], fingerprint string) (query string, args []any) {
	project, scoped := projectKey.Get()
	switch {
	case !scoped && fingerprint == "":
		const sqlQuery = `SELECT count(*), 0 FROM memory_chunks`
		return sqlQuery, nil
	case !scoped:
		const sqlQuery = `SELECT
 (SELECT count(*) FROM memory_chunks),
 (SELECT count(*) FROM memory_chunks c
  WHERE ` + proseKindClause + `
    AND c.id NOT IN (SELECT chunk_id FROM memory_embeddings WHERE fingerprint = :fp))`
		return sqlQuery, []any{sql.Named("fp", fingerprint)}
	case fingerprint == "":
		const sqlQuery = `SELECT count(*), 0 FROM memory_chunks WHERE project_key = :project`
		return sqlQuery, []any{sql.Named("project", project)}
	default:
		const sqlQuery = `SELECT
 (SELECT count(*) FROM memory_chunks WHERE project_key = :project),
 (SELECT count(*) FROM memory_chunks c
  WHERE c.project_key = :project
    AND ` + proseKindClause + `
    AND c.id NOT IN (SELECT chunk_id FROM memory_embeddings WHERE fingerprint = :fp))`
		return sqlQuery, []any{sql.Named("project", project), sql.Named("fp", fingerprint)}
	}
}

// StatusCounts counts all indexed chunks and embeddable prose chunks missing an active vector.
func (s *Service) StatusCounts(
	ctx context.Context,
	projectKey mo.Option[string],
	fingerprint string,
) (memory.IndexCounts, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := s.poolError(); err != nil {
		return memory.IndexCounts{}, err
	}
	query, args := statusCountsQuery(projectKey, fingerprint)
	var counts memory.IndexCounts
	row := s.reader.QueryRowContext(ctx, query, args...)
	if err := row.Scan(&counts.Chunks, &counts.EmbeddingsPending); err != nil {
		return memory.IndexCounts{}, fmt.Errorf("count indexed chunks and pending embeddings: %w", err)
	}
	return counts, nil
}

// ActiveEmbeddingFingerprint returns the fingerprint persisted for index catch-up, if any.
func (s *Service) ActiveEmbeddingFingerprint(ctx context.Context) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := s.poolError(); err != nil {
		return "", err
	}
	var fingerprint string
	const query = `SELECT value FROM memory_meta WHERE key = ?`
	err := s.reader.QueryRowContext(ctx, query, fingerprintKey).Scan(&fingerprint)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("get active embedding fingerprint: %w", err)
	}
	return fingerprint, nil
}

// Only the newest-root lookup needs the global prose index; the batch seeks by root.
const (
	pendingFilter = `
 LEFT JOIN memory_embeddings e ON e.chunk_id = c.id AND e.fingerprint = :fp
 WHERE ` + proseKindClause + ` AND e.chunk_id IS NULL AND c.id NOT IN (SELECT value FROM json_each(:skip))`
	pendingQuery = `SELECT ` + chunkColumns + ` FROM memory_chunks c` + pendingFilter + `
 AND c.root_task_id = (
 SELECT c.root_task_id FROM memory_chunks c INDEXED BY memory_chunks_embed_order` + pendingFilter + `
 ORDER BY c.created_at_ms DESC, c.id DESC LIMIT 1)
 ORDER BY c.created_at_ms DESC, c.id DESC LIMIT :limit`
)

// NextUnembeddedBatch picks the newest pending prose root and reads only its pending prose chunks.
func (s *Service) NextUnembeddedBatch(
	ctx context.Context,
	fingerprint string,
	skipIDs []int64,
	limit int,
) (_ []memory.Chunk, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if poolErr := s.poolError(); poolErr != nil {
		return nil, poolErr
	}
	if limit <= 0 {
		return nil, nil
	}
	skip, err := json.Marshal(skipIDs)
	if err != nil {
		return nil, fmt.Errorf("encode skipped embedding chunk IDs: %w", err)
	}
	rows, err := s.reader.QueryContext(
		ctx,
		pendingQuery,
		sql.Named("fp", fingerprint),
		sql.Named("skip", string(skip)),
		sql.Named("limit", limit),
	)
	if err != nil {
		return nil, fmt.Errorf("query pending embedding chunks: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var chunks []memory.Chunk
	for rows.Next() {
		chunk, scanErr := scanChunk(rows.Scan)
		if scanErr != nil {
			return nil, scanErr
		}
		chunks = append(chunks, chunk)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending embedding chunks: %w", err)
	}
	return chunks, nil
}

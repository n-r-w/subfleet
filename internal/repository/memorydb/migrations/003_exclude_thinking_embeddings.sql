-- +goose Up
DELETE FROM memory_embeddings
WHERE chunk_id IN (
    SELECT id FROM memory_chunks
    WHERE block_kind NOT IN ('user', 'assistant', 'outcome')
);

DROP INDEX IF EXISTS memory_chunks_embed_order;
CREATE INDEX memory_chunks_embed_order ON memory_chunks(created_at_ms DESC, id DESC)
    WHERE block_kind IN ('user', 'assistant', 'outcome');

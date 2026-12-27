-- +goose Up
DELETE FROM memory_embeddings
WHERE chunk_id IN (
    SELECT id FROM memory_chunks
    WHERE block_kind NOT IN ('user', 'assistant', 'thinking', 'outcome')
);

DELETE FROM memory_conversations
WHERE conversation_key IN (
    SELECT DISTINCT conversation_key FROM memory_chunks
    WHERE text LIKE '%"data"%'
      AND (text LIKE '%"image"%' OR text LIKE '%"audio"%' OR text LIKE '%"base64"%')
);

CREATE INDEX memory_chunks_content_hash ON memory_chunks(content_hash);
CREATE INDEX memory_chunks_embed_order ON memory_chunks(created_at_ms DESC, id DESC)
    WHERE block_kind IN ('user', 'assistant', 'thinking', 'outcome');

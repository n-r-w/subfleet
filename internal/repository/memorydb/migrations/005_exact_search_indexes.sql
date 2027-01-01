-- +goose Up
DROP INDEX IF EXISTS memory_chunks_project_time;
CREATE INDEX memory_chunks_kind_recency ON memory_chunks(block_kind, created_at_ms DESC, id DESC);
CREATE INDEX memory_chunks_project_kind_recency ON memory_chunks(project_key, block_kind, created_at_ms DESC, id DESC);

-- Replay current projections on catch-up while retaining embeddings for unchanged passages.
UPDATE memory_conversations SET last_source_cursor = 0, last_event_seq = 0;

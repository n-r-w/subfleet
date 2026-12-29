-- +goose Up
-- Reset derived managed conversation cursors so tool-call chunks re-index with readable
-- key: value arguments while unchanged prose chunks retain their existing embeddings via
-- content_hash and already-formatted delegated children are left untouched.
UPDATE memory_conversations SET last_source_cursor = 0, last_event_seq = 0
WHERE kind = 'managed_chat';

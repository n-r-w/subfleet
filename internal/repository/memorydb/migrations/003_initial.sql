-- +goose Up
CREATE TABLE memory_meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE memory_conversations (
    conversation_key TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('managed_chat', 'subagent')),
    root_task_id TEXT NOT NULL,
    parent_id TEXT,
    local_session_id TEXT,
    project_key TEXT NOT NULL,
    role TEXT,
    last_source_cursor INTEGER NOT NULL DEFAULT 0,
    last_event_seq INTEGER NOT NULL DEFAULT 0,
    updated_at_ms INTEGER NOT NULL
);
CREATE INDEX memory_conversations_root ON memory_conversations(root_task_id);
CREATE INDEX memory_conversations_project ON memory_conversations(project_key);

CREATE TABLE memory_chunks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    conversation_key TEXT NOT NULL REFERENCES memory_conversations(conversation_key) ON DELETE CASCADE,
    root_task_id TEXT NOT NULL,
    project_key TEXT NOT NULL,
    turn_ordinal INTEGER NOT NULL,
    chunk_index INTEGER NOT NULL,
    anchor_cursor INTEGER NOT NULL,
    anchor_slot INTEGER NOT NULL DEFAULT 0,
    block_kind TEXT NOT NULL CHECK (block_kind IN ('user', 'assistant', 'thinking', 'tool_call', 'tool_output', 'outcome')),
    created_at_ms INTEGER NOT NULL,
    text TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    UNIQUE(conversation_key, anchor_cursor, anchor_slot, block_kind, chunk_index)
);
CREATE INDEX memory_chunks_root_time ON memory_chunks(root_task_id, created_at_ms);
CREATE INDEX memory_chunks_content_hash ON memory_chunks(content_hash);
CREATE INDEX memory_chunks_embed_order ON memory_chunks(created_at_ms DESC, id DESC)
    WHERE block_kind IN ('user', 'assistant', 'outcome');
CREATE INDEX memory_chunks_conv_order ON memory_chunks(conversation_key, turn_ordinal, anchor_cursor, anchor_slot, chunk_index);

CREATE VIRTUAL TABLE memory_chunks_fts USING fts5(
    text, content='memory_chunks', content_rowid='id', tokenize='unicode61 remove_diacritics 2'
);

-- +goose StatementBegin
CREATE TRIGGER memory_chunks_ai AFTER INSERT ON memory_chunks BEGIN
    INSERT INTO memory_chunks_fts(rowid, text) VALUES (new.id, new.text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER memory_chunks_ad AFTER DELETE ON memory_chunks BEGIN
    INSERT INTO memory_chunks_fts(memory_chunks_fts, rowid, text) VALUES ('delete', old.id, old.text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER memory_chunks_au AFTER UPDATE ON memory_chunks BEGIN
    INSERT INTO memory_chunks_fts(memory_chunks_fts, rowid, text) VALUES ('delete', old.id, old.text);
    INSERT INTO memory_chunks_fts(rowid, text) VALUES (new.id, new.text);
END;
-- +goose StatementEnd

CREATE TABLE memory_embeddings (
    chunk_id INTEGER PRIMARY KEY REFERENCES memory_chunks(id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    dims INTEGER NOT NULL,
    vector BLOB NOT NULL,
    created_at_ms INTEGER NOT NULL
);
CREATE INDEX memory_embeddings_fp ON memory_embeddings(fingerprint);

-- +goose Up
CREATE TABLE managed_conversations (
 owner TEXT PRIMARY KEY NOT NULL REFERENCES managed_chats(orchestrator_id),
 settings TEXT NOT NULL, prepared TEXT, native_id TEXT, git_error TEXT,
 revision INTEGER NOT NULL, attempt_id INTEGER NOT NULL, status TEXT NOT NULL,
 diagnostic TEXT, blocked INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE managed_attempts (
 owner TEXT NOT NULL REFERENCES managed_conversations(owner), id INTEGER NOT NULL,
 prompt TEXT NOT NULL, delivery TEXT NOT NULL, outcome TEXT,
 PRIMARY KEY(owner,id)
);
CREATE UNIQUE INDEX one_active_managed_input ON managed_attempts(owner) WHERE outcome IS NULL;
CREATE TABLE managed_operations (
 id TEXT PRIMARY KEY NOT NULL, kind TEXT NOT NULL, target TEXT NOT NULL, digest TEXT NOT NULL,
 owner TEXT NOT NULL REFERENCES managed_conversations(owner), epoch INTEGER NOT NULL,
 attempt_id INTEGER, disposition TEXT NOT NULL, diagnostic TEXT,
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
CREATE INDEX admitted_operations ON managed_operations(owner,disposition);
CREATE TABLE managed_calls (
 id TEXT PRIMARY KEY NOT NULL, owner TEXT NOT NULL REFERENCES orchestrators(id),
 epoch INTEGER NOT NULL, attempt_id INTEGER, tool TEXT NOT NULL,
 target_id TEXT, effect INTEGER NOT NULL DEFAULT 0,
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
CREATE INDEX call_evidence ON managed_calls(owner,attempt_id) WHERE effect=1;
CREATE TABLE managed_events (
 id INTEGER PRIMARY KEY, owner TEXT NOT NULL REFERENCES managed_conversations(owner),
 attempt_id INTEGER, kind TEXT NOT NULL, item_id TEXT NOT NULL,
 body TEXT, tool TEXT, delta INTEGER, call_id TEXT REFERENCES managed_calls(id),
 diagnostic TEXT, outcome TEXT,
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
CREATE INDEX managed_items ON managed_events(owner,attempt_id,item_id,id);

-- Retain all existing cursor values while admitting references to managed facts.
ALTER TABLE session_activity RENAME TO previous_activity;
CREATE TABLE session_activity (
    cursor INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL,
    caller_id TEXT REFERENCES orchestrators(id),
    session_id TEXT REFERENCES sessions(id),
    seq INTEGER,
    execution_seq INTEGER GENERATED ALWAYS AS (CASE WHEN run_id IS NULL THEN seq END) VIRTUAL,
    run_id TEXT,
    revision INTEGER,
    prompt_number INTEGER,
    created_at_ms INTEGER,
    workflow_subms_ns INTEGER,
    managed_event INTEGER UNIQUE REFERENCES managed_events(id),
    UNIQUE (session_id, seq),
    FOREIGN KEY (session_id, execution_seq) REFERENCES session_events(session_id, seq) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (run_id, revision) REFERENCES workflow_events(run_id, revision),
    CHECK ((managed_event IS NOT NULL AND session_id IS NULL AND run_id IS NULL AND created_at_ms IS NOT NULL)
        OR (managed_event IS NULL AND ((session_id IS NOT NULL AND seq IS NOT NULL AND caller_id IS NOT NULL)
        OR (session_id IS NULL AND seq IS NULL AND run_id IS NOT NULL)))),
    CHECK (managed_event IS NOT NULL OR (run_id IS NULL AND revision IS NULL AND prompt_number IS NULL AND created_at_ms IS NULL AND workflow_subms_ns IS NULL)
        OR (run_id IS NOT NULL AND revision IS NOT NULL AND (prompt_number IS NULL) = (session_id IS NULL)
            AND created_at_ms IS NOT NULL AND workflow_subms_ns IS NOT NULL))
);

INSERT INTO session_activity(cursor,task_id,caller_id,session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns)
SELECT cursor,task_id,caller_id,session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns
FROM previous_activity;
DROP TABLE previous_activity;
CREATE INDEX task_cursor ON session_activity(task_id, cursor);
CREATE INDEX workflow_cursor ON session_activity(run_id, revision) WHERE run_id IS NOT NULL;

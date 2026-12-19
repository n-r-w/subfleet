-- +goose Up
CREATE TABLE managed_conversations (
 owner TEXT PRIMARY KEY NOT NULL REFERENCES managed_chats(orchestrator_id),
 settings TEXT NOT NULL, prepared TEXT, native_id TEXT, git_error TEXT,
 revision INTEGER NOT NULL, attempt_id INTEGER NOT NULL, status TEXT NOT NULL,
 diagnostic TEXT, blocked INTEGER NOT NULL DEFAULT 0, provisional_id TEXT
);
CREATE TABLE managed_attempts (
 owner TEXT NOT NULL REFERENCES managed_conversations(owner), id INTEGER NOT NULL,
 delivery TEXT NOT NULL, outcome TEXT, message_id INTEGER,
 queued INTEGER NOT NULL DEFAULT 0, selection TEXT NOT NULL DEFAULT '{}',
 PRIMARY KEY(owner,id)
);
CREATE UNIQUE INDEX one_active_managed_input ON managed_attempts(owner) WHERE outcome IS NULL;
CREATE TABLE managed_operations (
 id TEXT PRIMARY KEY NOT NULL, kind TEXT NOT NULL, target TEXT NOT NULL, digest TEXT NOT NULL,
 owner TEXT NOT NULL REFERENCES managed_conversations(owner), epoch INTEGER NOT NULL,
 attempt_id INTEGER, disposition TEXT NOT NULL, diagnostic TEXT,
 item_id INTEGER, revision INTEGER, run_id TEXT, input TEXT, capability_revision INTEGER,
 images TEXT NOT NULL DEFAULT '[]',
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
CREATE INDEX admitted_operations ON managed_operations(owner,disposition);
-- attempt_id is a managed attempt, never a delegated session's local counter.
CREATE TABLE managed_calls (
 id TEXT PRIMARY KEY NOT NULL, owner TEXT NOT NULL REFERENCES orchestrators(id),
 epoch INTEGER NOT NULL, attempt_id INTEGER, tool TEXT NOT NULL,
 target_id TEXT, target_attempt INTEGER, effect INTEGER NOT NULL DEFAULT 0,
 caller_session TEXT REFERENCES sessions(id), caller_attempt INTEGER, caller_prompt INTEGER,
 wait_any INTEGER NOT NULL DEFAULT 0, timeout_ns INTEGER NOT NULL DEFAULT 0, timed_out INTEGER,
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
CREATE INDEX call_evidence ON managed_calls(owner,attempt_id) WHERE effect=1;
CREATE INDEX caller_waits ON managed_calls(owner,attempt_id) WHERE tool='subagent_wait';
CREATE INDEX caller_actions ON managed_calls(caller_session) WHERE caller_session IS NOT NULL;
CREATE INDEX action_target ON managed_calls(target_id,target_attempt) WHERE target_id IS NOT NULL;
CREATE TABLE call_targets (
    call_id TEXT NOT NULL REFERENCES managed_calls(id),
    ordinal INTEGER NOT NULL,
    local_id TEXT NOT NULL,
    session_id TEXT REFERENCES sessions(id),
    attempt INTEGER, outcome TEXT, stopped_by TEXT, diagnostic TEXT,
    PRIMARY KEY (call_id,ordinal)
);
CREATE TABLE managed_events (
 id INTEGER PRIMARY KEY, owner TEXT NOT NULL REFERENCES managed_conversations(owner),
 attempt_id INTEGER, kind TEXT NOT NULL, item_id TEXT NOT NULL,
 body TEXT, tool TEXT, delta INTEGER, tool_id TEXT, tool_subject TEXT,
 tool_args BLOB, tool_failed INTEGER NOT NULL DEFAULT 0,
 diagnostic TEXT, outcome TEXT,
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
CREATE INDEX managed_items ON managed_events(owner,attempt_id,item_id,id);

-- The global cursor orders references, not copies of session or workflow data.
-- Standalone events have no session envelope; unowned runs use their own run ID.
-- A call does not belong to a managed conversation or advance session seq.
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
    call_id TEXT REFERENCES managed_calls(id),
    phase TEXT,
    diagnostic TEXT,
    UNIQUE (session_id, seq),
    UNIQUE (call_id, phase),
    FOREIGN KEY (session_id, execution_seq) REFERENCES session_events(session_id, seq) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (run_id, revision) REFERENCES workflow_events(run_id, revision),
    CHECK ((call_id IS NULL) = (phase IS NULL)),
    CHECK ((call_id IS NOT NULL) + (managed_event IS NOT NULL) + (run_id IS NOT NULL) + (execution_seq IS NOT NULL) = 1),
    CHECK ((seq IS NULL) = (session_id IS NULL)),
    CHECK (session_id IS NULL OR caller_id IS NOT NULL),
    CHECK ((run_id IS NULL AND revision IS NULL AND prompt_number IS NULL AND workflow_subms_ns IS NULL)
        OR (run_id IS NOT NULL AND revision IS NOT NULL AND (prompt_number IS NULL) = (session_id IS NULL)
            AND workflow_subms_ns IS NOT NULL)),
    CHECK ((created_at_ms IS NULL) = (execution_seq IS NOT NULL))
);

-- There was no cross-session cursor. Merge by recorded time while preserving each
-- journal's sequence even across equal timestamps and backwards clock changes.
WITH history AS (
    SELECT coalesce(o.task_id,s.orchestrator_id) AS task_id, s.orchestrator_id AS caller_id,
        a.session_id, a.seq, a.run_id, a.revision, a.prompt_number, a.created_at_ms, a.workflow_subms_ns,
        max(coalesce(x.created_at_ms,a.created_at_ms)) OVER (PARTITION BY a.session_id ORDER BY a.seq) AS stamp,
        a.rowid AS tie
    FROM previous_activity a
    JOIN sessions s ON s.id=a.session_id
    LEFT JOIN task_owners o ON o.owner_id=s.orchestrator_id
    LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
    UNION ALL
    SELECT coalesce(o.task_id,r.orchestrator_id,r.id), r.orchestrator_id, NULL, NULL, e.run_id, e.revision,
        NULL, e.created_at_ms, 0,
        max(e.created_at_ms) OVER (PARTITION BY e.run_id ORDER BY e.revision), e.rowid
    FROM workflow_events e JOIN workflow_runs r ON r.id=e.run_id
    LEFT JOIN task_owners o ON o.owner_id=r.orchestrator_id
    WHERE r.session_id IS NULL
)
INSERT INTO session_activity(task_id,caller_id,session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns)
SELECT task_id,caller_id,session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns
FROM history ORDER BY stamp, session_id, seq, tie;
DROP TABLE previous_activity;

CREATE INDEX task_cursor ON session_activity(task_id, cursor);
CREATE INDEX workflow_cursor ON session_activity(run_id, revision) WHERE run_id IS NOT NULL;

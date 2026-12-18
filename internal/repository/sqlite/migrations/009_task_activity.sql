-- +goose Up

CREATE TABLE managed_chats (
    orchestrator_id TEXT PRIMARY KEY NOT NULL REFERENCES orchestrators(id),
    configuration TEXT NOT NULL,
    title TEXT
);

CREATE INDEX registrations_by_parent ON orchestrators(parent_session_id);
-- sessions already has a unique index starting with orchestrator_id.
CREATE INDEX workflows_by_session ON workflow_runs(session_id);
CREATE INDEX workflows_by_owner ON workflow_runs(orchestrator_id);

-- Walk every registration of each parent, regardless of session state.
CREATE VIEW task_owners AS
WITH RECURSIVE owners(task_id, owner_id) AS (
    SELECT id, id FROM orchestrators WHERE parent_session_id IS NULL
    UNION ALL
    SELECT o.task_id, child.id FROM owners o
    JOIN sessions s ON s.orchestrator_id=o.owner_id
    JOIN orchestrators child ON child.parent_session_id=s.id
)
SELECT task_id, owner_id FROM owners;

-- The global cursor orders references, not copies of session or workflow data.
-- Standalone events have no session envelope; unowned runs use their own run ID.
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
    UNIQUE (session_id, seq),
    FOREIGN KEY (session_id, execution_seq) REFERENCES session_events(session_id, seq) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (run_id, revision) REFERENCES workflow_events(run_id, revision),
    CHECK ((session_id IS NOT NULL AND seq IS NOT NULL AND caller_id IS NOT NULL)
        OR (session_id IS NULL AND seq IS NULL AND run_id IS NOT NULL)),
    CHECK ((run_id IS NULL AND revision IS NULL AND prompt_number IS NULL AND created_at_ms IS NULL AND workflow_subms_ns IS NULL)
        OR (run_id IS NOT NULL AND revision IS NOT NULL AND (prompt_number IS NULL) = (session_id IS NULL)
            AND created_at_ms IS NOT NULL AND workflow_subms_ns IS NOT NULL))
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
CREATE INDEX settlement_events ON session_events(kind, session_id, seq)
    WHERE kind IN ('turn_finished','steering_failed','submission_failed');
CREATE INDEX exit_events ON workflow_events(kind,run_id,revision) WHERE kind='exit';

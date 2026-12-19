-- +goose Up

CREATE TABLE managed_chats (
    orchestrator_id TEXT PRIMARY KEY NOT NULL REFERENCES orchestrators(id),
    configuration TEXT NOT NULL,
    title TEXT,
    controls TEXT NOT NULL DEFAULT '{}'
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

-- Older sessions retain the native tool projector through their last known event.
ALTER TABLE sessions ADD COLUMN legacy_tool_seq INTEGER NOT NULL DEFAULT 0;
UPDATE sessions SET legacy_tool_seq=last_event_seq;
CREATE INDEX settlement_events ON session_events(kind, session_id, seq)
    WHERE kind IN ('turn_finished','steering_failed','submission_failed');
CREATE INDEX exit_events ON workflow_events(kind,run_id,revision) WHERE kind='exit';

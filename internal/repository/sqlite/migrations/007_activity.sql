-- +goose Up
-- Execution facts retain their original sequence keys. Only workflow entries need
-- separate prompt and envelope timestamps (assignment can predate reservation).
CREATE TABLE session_activity (
    session_id TEXT NOT NULL REFERENCES sessions(id),
    seq INTEGER NOT NULL,
    execution_seq INTEGER GENERATED ALWAYS AS (CASE WHEN run_id IS NULL THEN seq END) VIRTUAL,
    run_id TEXT,
    revision INTEGER,
    prompt_number INTEGER,
    created_at_ms INTEGER,
    workflow_subms_ns INTEGER,
    PRIMARY KEY (session_id, seq),
    FOREIGN KEY (session_id, execution_seq) REFERENCES session_events(session_id, seq) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (run_id, revision) REFERENCES workflow_events(run_id, revision),
    CHECK ((run_id IS NULL AND revision IS NULL AND prompt_number IS NULL AND created_at_ms IS NULL AND workflow_subms_ns IS NULL)
        OR (run_id IS NOT NULL AND revision IS NOT NULL AND prompt_number IS NOT NULL AND created_at_ms IS NOT NULL AND workflow_subms_ns IS NOT NULL))
);

INSERT INTO session_activity(session_id, seq)
SELECT session_id, seq FROM session_events WHERE kind <> 'workflow';

-- Do not infer entries for absent mirrors. Reject a missing, foreign or
-- inconsistent canonical event rather than removing its only historical facts.
-- Legacy workflow clocks were UTC RFC3339Nano, while canonical clocks are ms.
WITH mirrors AS (
    SELECT session_id, seq, prompt_number, created_at_ms,
           json_extract(payload_json, '$.workflow') AS w,
           json_extract(payload_json, '$.workflow.created_at') AS stamp
    FROM session_events WHERE kind = 'workflow'
), clocks AS (
    SELECT *, CAST(substr(rtrim(substr(stamp, 21), 'Z') || '000000000', 1, 9) AS INTEGER) AS ns
    FROM mirrors
)
INSERT INTO session_activity(session_id, seq, run_id, revision, prompt_number, created_at_ms, workflow_subms_ns)
SELECT m.session_id, m.seq, e.run_id, e.revision, m.prompt_number, m.created_at_ms, m.ns % 1000000
FROM clocks m
LEFT JOIN workflow_runs r ON r.session_id = m.session_id AND r.id = json_extract(m.w, '$.run_id')
LEFT JOIN workflow_events e ON e.run_id = r.id AND e.revision = json_extract(m.w, '$.revision')
    AND e.workflow_id = json_extract(m.w, '$.workflow_id') AND e.kind = json_extract(m.w, '$.kind')
    AND e.from_stage_id IS json_extract(m.w, '$.from.id') AND e.from_stage_summary IS json_extract(m.w, '$.from.summary')
    AND e.to_stage_id IS json_extract(m.w, '$.to.id') AND e.to_stage_summary IS json_extract(m.w, '$.to.summary')
    AND e.ground IS json_extract(m.w, '$.ground') AND e.basis IS json_extract(m.w, '$.basis')
    AND e.reason IS json_extract(m.w, '$.reason') AND e.successor_id IS json_extract(m.w, '$.successor_id')
    AND e.successor_workflow_id IS json_extract(m.w, '$.successor_workflow_id')
    AND e.successor_stage_id IS json_extract(m.w, '$.successor_stage.id')
    AND e.successor_stage_summary IS json_extract(m.w, '$.successor_stage.summary')
    AND e.created_at_ms = unixepoch(substr(m.stamp, 1, 19)) * 1000 + m.ns / 1000000;

DELETE FROM session_events WHERE kind = 'workflow';

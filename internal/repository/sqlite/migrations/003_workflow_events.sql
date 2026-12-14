-- +goose Up
CREATE TABLE workflow_events (
    run_id TEXT NOT NULL REFERENCES workflow_runs(id),
    revision INTEGER NOT NULL,
    kind TEXT NOT NULL,
    workflow_id TEXT NOT NULL,
    from_stage_id TEXT,
    from_stage_summary TEXT,
    to_stage_id TEXT,
    to_stage_summary TEXT,
    ground TEXT,
    basis TEXT,
    reason TEXT,
    successor_id TEXT,
    successor_workflow_id TEXT,
    successor_stage_id TEXT,
    successor_stage_summary TEXT,
    created_at_ms INTEGER NOT NULL,
    PRIMARY KEY (run_id, revision)
);

CREATE INDEX workflow_events_run ON workflow_events (run_id, revision);

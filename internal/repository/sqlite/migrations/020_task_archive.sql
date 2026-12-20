-- +goose Up
ALTER TABLE orchestrators ADD COLUMN archived_at_ms INTEGER;
ALTER TABLE workflow_runs ADD COLUMN archived_at_ms INTEGER;

CREATE INDEX orchestrators_archived ON orchestrators(archived_at_ms) WHERE parent_session_id IS NULL;
CREATE INDEX workflow_runs_standalone_archived ON workflow_runs(archived_at_ms)
WHERE orchestrator_id IS NULL AND session_id IS NULL;

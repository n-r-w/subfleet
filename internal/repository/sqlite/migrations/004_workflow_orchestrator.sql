-- +goose Up
DROP INDEX workflow_standalone_key;
DROP INDEX workflow_session_key;
DROP INDEX workflow_directory;

ALTER TABLE workflow_runs DROP COLUMN start_key;
ALTER TABLE workflow_runs ADD COLUMN orchestrator_id TEXT REFERENCES orchestrators(id);
ALTER TABLE workflow_runs ADD COLUMN description TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX workflow_orchestrator_active ON workflow_runs (orchestrator_id) WHERE status = 'active';
CREATE INDEX workflow_orchestrator_directory ON workflow_runs (orchestrator_id, physical_cwd, updated_at_ms DESC)
    WHERE status = 'active' AND session_id IS NULL;

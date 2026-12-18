-- +goose Up
-- An external or delegated owner retains its bearer. A managed owner has
-- a monotone handle epoch and a verifier only while bound to a process.
ALTER TABLE orchestrators ALTER COLUMN token_hash DROP NOT NULL;
ALTER TABLE orchestrators ADD COLUMN managed_epoch INTEGER
    CHECK (managed_epoch IS NULL OR (parent_session_id IS NULL AND managed_epoch >= 0));
CREATE INDEX workflow_runs_by_owner ON workflow_runs(orchestrator_id);

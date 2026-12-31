-- +goose Up
ALTER TABLE orchestrators ADD COLUMN restored_at_ms INTEGER;
ALTER TABLE workflow_runs ADD COLUMN restored_at_ms INTEGER;

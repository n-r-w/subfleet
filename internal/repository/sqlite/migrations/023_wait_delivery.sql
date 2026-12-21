-- +goose Up
ALTER TABLE execution_attempts ADD COLUMN delivered_at_ms INTEGER;
ALTER TABLE managed_calls DROP COLUMN wait_any;
ALTER TABLE call_targets ADD COLUMN inactive INTEGER NOT NULL DEFAULT 0;

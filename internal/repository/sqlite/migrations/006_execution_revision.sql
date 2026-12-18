-- +goose Up
-- Existing snapshots and new reservations both start at the first execution revision.
ALTER TABLE sessions ADD COLUMN execution_revision INTEGER NOT NULL DEFAULT 1;

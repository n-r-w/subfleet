-- +goose Up
ALTER TABLE managed_calls ADD COLUMN target_attempt INTEGER;
ALTER TABLE execution_attempts ADD COLUMN stopped_by TEXT;
ALTER TABLE turn_results ADD COLUMN stopped_by TEXT;

-- Preparation precedes allocation of a caller-local ID. A failed eligibility
-- probe must not consume one or create an incomplete session.
CREATE TABLE launch_reservations (
 id TEXT PRIMARY KEY NOT NULL, owner TEXT NOT NULL REFERENCES orchestrators(id), name TEXT NOT NULL
);
CREATE TABLE stop_members (
 operation TEXT NOT NULL REFERENCES managed_operations(id) DEFERRABLE INITIALLY DEFERRED,
 id TEXT NOT NULL, name TEXT NOT NULL, epoch INTEGER NOT NULL, attempt INTEGER NOT NULL,
 owner TEXT NOT NULL, local_id TEXT NOT NULL, preparing INTEGER NOT NULL,
 disposition TEXT NOT NULL, stopped_by TEXT, diagnostic TEXT, retained INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(operation,id)
);
CREATE INDEX stopping_work ON stop_members(id,attempt,disposition);
CREATE TABLE stop_exclusions (
 operation TEXT NOT NULL REFERENCES managed_operations(id) DEFERRABLE INITIALLY DEFERRED,
 id TEXT NOT NULL, PRIMARY KEY(id,operation)
);

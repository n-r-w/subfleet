-- +goose Up
-- The unique (call_id, phase) entry in session_activity is the committed proof.
DROP INDEX call_evidence;
ALTER TABLE managed_calls DROP COLUMN effect;
CREATE INDEX call_evidence ON managed_calls(owner,attempt_id) WHERE attempt_id IS NOT NULL;

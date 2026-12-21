-- +goose Up
ALTER TABLE managed_events ADD COLUMN tool_server TEXT;
ALTER TABLE managed_events ADD COLUMN tool_output TEXT;
ALTER TABLE sessions DROP COLUMN legacy_tool_seq;

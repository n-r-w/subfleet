-- +goose Up
ALTER TABLE managed_events ADD COLUMN tool_server TEXT;
ALTER TABLE managed_events ADD COLUMN tool_output TEXT;

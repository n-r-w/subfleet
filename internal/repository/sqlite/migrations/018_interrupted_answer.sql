-- +goose Up
ALTER TABLE managed_events ADD COLUMN interrupted_answer_id TEXT;

-- +goose Up
ALTER TABLE stop_members ADD COLUMN action_id TEXT NOT NULL DEFAULT '';

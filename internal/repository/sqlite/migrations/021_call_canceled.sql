-- +goose Up
ALTER TABLE managed_calls ADD COLUMN canceled INTEGER NOT NULL DEFAULT 0;

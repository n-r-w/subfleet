-- +goose Up

ALTER TABLE projects ADD COLUMN memory_excluded INTEGER NOT NULL DEFAULT 0 CHECK (memory_excluded IN (0, 1));

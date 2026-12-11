-- +goose Up
ALTER TABLE sessions ADD COLUMN git_common_dir TEXT;

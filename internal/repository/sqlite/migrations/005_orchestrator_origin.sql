-- +goose Up
ALTER TABLE orchestrators ADD COLUMN cwd TEXT;
ALTER TABLE orchestrators ADD COLUMN physical_cwd TEXT;
ALTER TABLE orchestrators ADD COLUMN git_common_dir TEXT;

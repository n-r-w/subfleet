-- +goose Up
ALTER TABLE sessions ADD COLUMN git_common_dir TEXT;

-- +goose Down
ALTER TABLE sessions DROP COLUMN git_common_dir;

-- +goose Up
ALTER TABLE managed_events ADD COLUMN nested_tools BLOB;

-- +goose Down
ALTER TABLE managed_events DROP COLUMN nested_tools;

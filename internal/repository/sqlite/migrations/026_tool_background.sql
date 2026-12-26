-- +goose Up
ALTER TABLE managed_events ADD COLUMN tool_background INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE managed_events DROP COLUMN tool_background;

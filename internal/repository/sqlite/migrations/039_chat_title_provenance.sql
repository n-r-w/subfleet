-- +goose Up
ALTER TABLE managed_chats ADD COLUMN title_source TEXT NOT NULL DEFAULT '';
UPDATE managed_chats SET title_source = 'manual' WHERE title IS NOT NULL;

-- +goose Down
ALTER TABLE managed_chats DROP COLUMN title_source;

-- +goose Up
ALTER TABLE managed_conversations ADD COLUMN context_used_tokens INTEGER;
ALTER TABLE managed_conversations ADD COLUMN context_limit_tokens INTEGER;

-- +goose Down
ALTER TABLE managed_conversations DROP COLUMN context_limit_tokens;
ALTER TABLE managed_conversations DROP COLUMN context_used_tokens;

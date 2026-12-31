-- +goose Up
ALTER TABLE sessions ADD COLUMN context_used_tokens INTEGER;
ALTER TABLE sessions ADD COLUMN context_limit_tokens INTEGER;

-- +goose Down
ALTER TABLE sessions DROP COLUMN context_limit_tokens;
ALTER TABLE sessions DROP COLUMN context_used_tokens;

-- +goose Up
ALTER TABLE managed_conversations ADD COLUMN usage_total_tokens INTEGER;
ALTER TABLE managed_conversations ADD COLUMN usage_input_tokens INTEGER;
ALTER TABLE managed_conversations ADD COLUMN usage_output_tokens INTEGER;
ALTER TABLE managed_conversations ADD COLUMN usage_cached_input_tokens INTEGER;
ALTER TABLE managed_conversations ADD COLUMN usage_cost_amount REAL;
ALTER TABLE managed_conversations ADD COLUMN usage_cost_currency TEXT;

ALTER TABLE sessions ADD COLUMN usage_total_tokens INTEGER;
ALTER TABLE sessions ADD COLUMN usage_input_tokens INTEGER;
ALTER TABLE sessions ADD COLUMN usage_output_tokens INTEGER;
ALTER TABLE sessions ADD COLUMN usage_cached_input_tokens INTEGER;
ALTER TABLE sessions ADD COLUMN usage_cost_amount REAL;
ALTER TABLE sessions ADD COLUMN usage_cost_currency TEXT;

-- +goose Down
ALTER TABLE sessions DROP COLUMN usage_cost_currency;
ALTER TABLE sessions DROP COLUMN usage_cost_amount;
ALTER TABLE sessions DROP COLUMN usage_cached_input_tokens;
ALTER TABLE sessions DROP COLUMN usage_output_tokens;
ALTER TABLE sessions DROP COLUMN usage_input_tokens;
ALTER TABLE sessions DROP COLUMN usage_total_tokens;

ALTER TABLE managed_conversations DROP COLUMN usage_cost_currency;
ALTER TABLE managed_conversations DROP COLUMN usage_cost_amount;
ALTER TABLE managed_conversations DROP COLUMN usage_cached_input_tokens;
ALTER TABLE managed_conversations DROP COLUMN usage_output_tokens;
ALTER TABLE managed_conversations DROP COLUMN usage_input_tokens;
ALTER TABLE managed_conversations DROP COLUMN usage_total_tokens;

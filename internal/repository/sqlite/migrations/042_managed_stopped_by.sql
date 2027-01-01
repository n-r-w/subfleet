-- +goose Up
ALTER TABLE managed_attempts ADD COLUMN stopped_by TEXT;
UPDATE managed_attempts SET stopped_by = 'user' WHERE outcome = 'stopped' AND stopped_by IS NULL;

-- +goose Down
ALTER TABLE managed_attempts DROP COLUMN stopped_by;

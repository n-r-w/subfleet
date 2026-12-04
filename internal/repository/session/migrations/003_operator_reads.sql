-- +goose Up

CREATE INDEX sessions_physical_cwd ON sessions (physical_cwd COLLATE BINARY);
CREATE INDEX sessions_last_turn ON sessions (last_turn_at_ms);

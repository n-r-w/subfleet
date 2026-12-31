-- +goose Up
CREATE TABLE managed_orchestrator_state (
    configuration TEXT PRIMARY KEY NOT NULL,
    backend_binding TEXT NOT NULL,
    catalog_json TEXT NOT NULL DEFAULT '{}',
    catalog_updated_at_ms INTEGER,
    default_model TEXT NOT NULL DEFAULT '',
    default_thinking TEXT NOT NULL DEFAULT '',
    static_model TEXT NOT NULL DEFAULT '',
    static_thinking TEXT NOT NULL DEFAULT ''
);

ALTER TABLE managed_conversations ADD COLUMN launch_failed INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE managed_conversations DROP COLUMN launch_failed;
DROP TABLE managed_orchestrator_state;

-- +goose Up
CREATE TABLE shared_settings (
    scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
    project_key TEXT NOT NULL DEFAULT '',
    namespace TEXT NOT NULL CHECK (length(trim(namespace)) > 0),
    payload_json TEXT NOT NULL CHECK (json_valid(payload_json) AND json_type(payload_json) = 'object'),
    updated_at_ms INTEGER NOT NULL,
    PRIMARY KEY (scope, project_key, namespace),
    CHECK (
        (scope = 'global' AND project_key = '')
        OR (scope = 'project' AND length(trim(project_key)) > 0)
    )
) WITHOUT ROWID;

-- +goose Down
DROP TABLE shared_settings;

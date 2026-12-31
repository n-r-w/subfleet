-- +goose Up
CREATE TABLE project_groups (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL
);

CREATE UNIQUE INDEX project_groups_name_ci ON project_groups(lower(name));

CREATE TABLE project_group_memberships (
    project_key TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
    group_id TEXT NOT NULL REFERENCES project_groups(id) ON DELETE CASCADE,
    created_at_ms INTEGER NOT NULL,
    PRIMARY KEY (project_key, group_id)
) WITHOUT ROWID;

CREATE INDEX project_group_memberships_group_id
    ON project_group_memberships(group_id, project_key);

-- +goose Down
DROP TABLE project_group_memberships;
DROP TABLE project_groups;

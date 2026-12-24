-- +goose Up

CREATE TABLE projects (
    key TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    root_path TEXT NOT NULL,
    git_common_dir TEXT,
    explicit INTEGER NOT NULL DEFAULT 0,
    setup_script TEXT,
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL,
    CHECK (explicit IN (0, 1)),
    CHECK (git_common_dir IS NULL OR git_common_dir <> '')
);

CREATE UNIQUE INDEX projects_git_common_dir
    ON projects(git_common_dir) WHERE git_common_dir IS NOT NULL;
CREATE INDEX projects_root_path
    ON projects(root_path COLLATE BINARY);

CREATE TABLE worktrees (
    id TEXT PRIMARY KEY NOT NULL,
    project_key TEXT NOT NULL REFERENCES projects(key),
    path TEXT NOT NULL,
    ownership TEXT NOT NULL CHECK (ownership IN ('managed', 'external')),
    base_ref TEXT,
    last_known_branch TEXT,
    status TEXT NOT NULL CHECK (status IN ('creating', 'ready', 'removed')),
    created_branch TEXT,
    created_branch_oid TEXT,
    cleanup_diagnostic TEXT,
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL,
    removed_at_ms INTEGER,
    CHECK ((status = 'removed') = (removed_at_ms IS NOT NULL))
);

CREATE INDEX worktrees_project_status ON worktrees(project_key, status);
CREATE UNIQUE INDEX worktrees_active_path
    ON worktrees(path COLLATE BINARY) WHERE status IN ('creating', 'ready');

ALTER TABLE orchestrators
    ADD COLUMN worktree_id TEXT REFERENCES worktrees(id) ON DELETE SET NULL;

CREATE INDEX orchestrators_worktree_id
    ON orchestrators(worktree_id) WHERE worktree_id IS NOT NULL;
CREATE INDEX orchestrators_git_common_dir
    ON orchestrators(git_common_dir)
    WHERE git_common_dir IS NOT NULL AND parent_session_id IS NULL;

ALTER TABLE launch_reservations
    ADD COLUMN physical_cwd TEXT;

-- +goose Up

CREATE TABLE sequences (
    name TEXT PRIMARY KEY NOT NULL,
    last_value INTEGER NOT NULL
);

CREATE TABLE orchestrators (
    id TEXT PRIMARY KEY NOT NULL,
    token_hash TEXT UNIQUE NOT NULL,
    agent TEXT NOT NULL,
    parent_session_id TEXT REFERENCES sessions(id),
    initialized_at_ms INTEGER NOT NULL,
    last_local_seq INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    orchestrator_id TEXT NOT NULL REFERENCES orchestrators(id),
    local_session_id TEXT NOT NULL,
    agent TEXT NOT NULL,
    backend TEXT NOT NULL,
    driver TEXT NOT NULL,
    initiator TEXT NOT NULL,
    session_token TEXT UNIQUE,
    pending_run_id TEXT,
    cwd TEXT NOT NULL,
    physical_cwd TEXT NOT NULL,
    description TEXT NOT NULL,
    status TEXT NOT NULL,
    outcome TEXT,
    prompt_number INTEGER NOT NULL,
    last_event_seq INTEGER NOT NULL,
    backend_session_id TEXT,
    handler_id TEXT NOT NULL,
    installed_version TEXT NOT NULL,
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL,
    last_activity_at_ms INTEGER NOT NULL,
    turn_started_at_ms INTEGER,
    last_turn_at_ms INTEGER,
    launch_settings_json TEXT NOT NULL,
    driver_launch_json TEXT NOT NULL,
    managed_agent_json TEXT,
    runtime_json TEXT,
    observation_json TEXT,
    last_failure_json TEXT,
    UNIQUE (orchestrator_id, local_session_id)
);

CREATE TABLE turn_results (
    session_id TEXT NOT NULL REFERENCES sessions(id),
    prompt_number INTEGER NOT NULL,
    outcome TEXT NOT NULL,
    response TEXT,
    failure_json TEXT,
    completed_at_ms INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    PRIMARY KEY (session_id, prompt_number)
);

CREATE TABLE session_events (
    session_id TEXT NOT NULL REFERENCES sessions(id),
    seq INTEGER NOT NULL,
    prompt_number INTEGER NOT NULL,
    kind TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    created_at_ms INTEGER NOT NULL,
    PRIMARY KEY (session_id, seq)
);

CREATE INDEX sessions_initiator ON sessions (initiator);
CREATE INDEX sessions_physical_cwd ON sessions (physical_cwd COLLATE BINARY);
CREATE INDEX sessions_last_turn ON sessions (last_turn_at_ms);

CREATE TABLE workflow_runs (
    id TEXT PRIMARY KEY NOT NULL,
    workflow_id TEXT NOT NULL,
    agent TEXT NOT NULL,
    session_id TEXT REFERENCES sessions(id),
    initiator TEXT NOT NULL,
    cwd TEXT NOT NULL,
    physical_cwd TEXT NOT NULL,
    git_common_dir TEXT,
    start_key TEXT,
    definition_json TEXT NOT NULL,
    route_json TEXT NOT NULL,
    visited_json TEXT NOT NULL,
    stage_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    status TEXT NOT NULL,
    last_ground TEXT,
    last_basis TEXT,
    reason TEXT,
    successor_id TEXT REFERENCES workflow_runs(id) DEFERRABLE INITIALLY DEFERRED,
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL
);

CREATE INDEX workflow_active ON workflow_runs (status) WHERE status = 'active';
CREATE INDEX workflow_changes ON workflow_runs (updated_at_ms);
CREATE UNIQUE INDEX workflow_main_key ON workflow_runs (agent, start_key) WHERE session_id IS NULL;
CREATE UNIQUE INDEX workflow_session_key ON workflow_runs (session_id, start_key);
CREATE UNIQUE INDEX workflow_session_active ON workflow_runs (session_id) WHERE status = 'active';
CREATE INDEX workflow_directory ON workflow_runs (agent, physical_cwd, updated_at_ms DESC)
    WHERE status = 'active' AND session_id IS NULL;

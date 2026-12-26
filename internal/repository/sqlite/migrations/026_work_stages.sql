-- +goose Up
CREATE TABLE work_stages (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    category TEXT NOT NULL CHECK (category IN ('research', 'active', 'waiting', 'on_hold')),
    sort_order INTEGER NOT NULL CHECK (sort_order >= 0),
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL
);

CREATE UNIQUE INDEX work_stages_name_ci ON work_stages(lower(name));
CREATE INDEX work_stages_category_order ON work_stages(category, sort_order, id);

INSERT INTO work_stages(id, name, category, sort_order, created_at_ms, updated_at_ms)
SELECT id, name, category, 0, timestamp, timestamp
FROM (SELECT CAST(round(unixepoch('subsec') * 1000) AS INTEGER) AS timestamp)
CROSS JOIN (
    SELECT 'research' AS id, 'Research' AS name, 'research' AS category
    UNION ALL SELECT 'in_progress', 'In progress', 'active'
    UNION ALL SELECT 'waiting_review', 'Waiting review', 'waiting'
    UNION ALL SELECT 'on_hold', 'On hold', 'on_hold'
);

ALTER TABLE orchestrators ADD COLUMN work_stage_id TEXT REFERENCES work_stages(id) ON DELETE SET NULL
    CHECK (work_stage_id IS NULL OR parent_session_id IS NULL);
ALTER TABLE workflow_runs ADD COLUMN work_stage_id TEXT REFERENCES work_stages(id) ON DELETE SET NULL
    CHECK (work_stage_id IS NULL OR (orchestrator_id IS NULL AND session_id IS NULL));

CREATE INDEX orchestrators_work_stage ON orchestrators(work_stage_id)
WHERE work_stage_id IS NOT NULL AND parent_session_id IS NULL;
CREATE INDEX workflow_runs_standalone_work_stage ON workflow_runs(work_stage_id)
WHERE work_stage_id IS NOT NULL AND orchestrator_id IS NULL AND session_id IS NULL;

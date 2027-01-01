package taskroot

// TaskSessionTreeCTE carries each direct session's project through its descendants.
const TaskSessionTreeCTE = `task_session_tree(session_id,root_orchestrator_id,project_git_dir,project_dir) AS (
 SELECT s.id,o.id,coalesce(s.git_common_dir,''),
        CASE WHEN coalesce(s.git_common_dir,'')<>'' THEN '' ELSE s.physical_cwd END
 FROM orchestrators o JOIN sessions s ON s.orchestrator_id=o.id
 WHERE o.id=? AND o.parent_session_id IS NULL
 UNION
 SELECT child_s.id,t.root_orchestrator_id,t.project_git_dir,t.project_dir
 FROM task_session_tree t JOIN orchestrators child_o ON child_o.parent_session_id=t.session_id
 JOIN sessions child_s ON child_s.orchestrator_id=child_o.id
 )`

// SessionRootOriginCTE resolves one session's direct ancestor and stops at repeated session IDs.
const SessionRootOriginCTE = `lineage(session_id, cur_session_id, cur_orch_id, visited) AS (
    SELECT s.id, s.id, s.orchestrator_id, ',' || s.id || ','
    FROM sessions s
    WHERE s.id = ?
    UNION ALL
    SELECT c.session_id, p.id, p.orchestrator_id, c.visited || p.id || ','
    FROM lineage c
    JOIN orchestrators o ON o.id = c.cur_orch_id
    JOIN sessions p ON p.id = o.parent_session_id
    WHERE o.parent_session_id IS NOT NULL
      AND instr(c.visited, ',' || o.parent_session_id || ',') = 0
),
roots AS (
    SELECT
        c.session_id,
        c.cur_orch_id AS root_orchestrator_id,
        COALESCE(root.git_common_dir, '') AS project_git_dir,
        CASE
            WHEN COALESCE(root.git_common_dir, '') != '' THEN ''
            ELSE root.physical_cwd
        END AS project_dir
    FROM lineage c
    JOIN orchestrators o ON o.id = c.cur_orch_id
    JOIN sessions root ON root.id = c.cur_session_id
    WHERE o.parent_session_id IS NULL
       OR instr(c.visited, ',' || o.parent_session_id || ',') > 0
)`

// parentSteps climbs from each owner through its parent session by primary key.
// UNION bounds traversal to distinct owners even if an edge repeats.
const parentSteps = `
 UNION
 SELECT o.id,o.parent_session_id FROM lineage l JOIN sessions s ON s.id=l.parent
 JOIN orchestrators o ON o.id=s.orchestrator_id
)`

// SessionLineageCTE starts at the owner of session ?1.
const SessionLineageCTE = `lineage(id,parent) AS (
 SELECT o.id,o.parent_session_id FROM sessions s JOIN orchestrators o ON o.id=s.orchestrator_id
 WHERE s.id=?1` + parentSteps

// OwnerLineageCTE starts at the single owner supplied by owner_seed(id).
const OwnerLineageCTE = `lineage(id,parent) AS (
 SELECT o.id,o.parent_session_id FROM orchestrators o WHERE o.id=(SELECT id FROM owner_seed)` + parentSteps

// BoundOwnerLineageCTE binds the owner directly for admission checks.
const BoundOwnerLineageCTE = `WITH RECURSIVE owner_seed(id) AS (VALUES (?)), ` + OwnerLineageCTE

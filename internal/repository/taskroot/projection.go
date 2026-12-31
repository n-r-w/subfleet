// Package taskroot owns the Workbench root membership and canonical origin SQL.
package taskroot

// RootSeedCTE binds the target once, after any caller-owned CTE parameters.
const RootSeedCTE = `target_root(id) AS (VALUES (?))`

// Root selection shares eligibility predicates across scoped and fleet reads.
const (
	registeredRoot = `SELECT o.id,o.initialized_at_ms,o.cwd,o.physical_cwd,o.git_common_dir,m.configuration,m.title,
        o.archived_at_ms,o.restored_at_ms,o.work_stage_id,0 AS standalone
 FROM orchestrators o LEFT JOIN managed_chats m ON m.orchestrator_id=o.id WHERE o.parent_session_id IS NULL
 AND (m.orchestrator_id IS NOT NULL
   OR EXISTS (SELECT 1 FROM sessions WHERE orchestrator_id=o.id)
   OR EXISTS (SELECT 1 FROM workflow_runs WHERE orchestrator_id=o.id)
   OR EXISTS (SELECT 1 FROM session_activity WHERE task_id=o.id AND call_id IS NOT NULL))`
	standaloneRun  = `r.session_id IS NULL AND r.orchestrator_id IS NULL`
	standaloneRoot = `SELECT r.id,r.created_at_ms,NULL,NULL,NULL,NULL,NULL,
        r.archived_at_ms,r.restored_at_ms,r.work_stage_id,1
 FROM workflow_runs r WHERE ` + standaloneRun
	rootUnion  = ` UNION ALL `
	rootTarget = `(SELECT id FROM target_root)`
)

// VisibleRootsCTE selects standalone runs and registered roots with observable work or a managed chat.
const VisibleRootsCTE = `roots AS (` + registeredRoot + rootUnion + standaloneRoot + `)`

// ScopedVisibleRootsCTE applies the same membership predicates on indexed target IDs.
const ScopedVisibleRootsCTE = `roots AS (` + registeredRoot + ` AND o.id=` + rootTarget +
	rootUnion + standaloneRoot + ` AND r.id=` + rootTarget + `)`

// ScopedOwnersCTE walks registrations downward from the one requested root.
const ScopedOwnersCTE = `task_members(task_id,owner_id) AS (
 SELECT id,id FROM orchestrators WHERE id=` + rootTarget + ` AND parent_session_id IS NULL
 UNION
 SELECT o.task_id,child.id FROM task_members o
 JOIN sessions s ON s.orchestrator_id=o.owner_id
 JOIN orchestrators child ON child.parent_session_id=s.id
 )`

// Workflow projections share metadata joins after resolving each run's owner.
const (
	runColumns = `r.id,r.workflow_id,r.session_id,r.stage_id,r.status,
        r.description,r.cwd,r.physical_cwd,r.git_common_dir,r.initiator,r.reason,r.revision,r.updated_at_ms`
	runActivity = ` LEFT JOIN session_activity a ON a.run_id=r.id AND a.revision=r.revision
 LEFT JOIN workflow_events e ON e.run_id=r.id AND e.revision=r.revision`
	runDetails = `,a.cursor,coalesce(e.to_stage_summary,e.from_stage_summary) AS stage_summary`
)

// runsCTE resolves owned workflows and keeps ownerless runs addressable by their own IDs.
const runsCTE = `runs AS (
 SELECT coalesce(o.task_id,r.id) AS task_id,` + runColumns + runDetails + `
 FROM workflow_runs r LEFT JOIN sessions s ON s.id=r.session_id
 LEFT JOIN task_owners o ON o.owner_id=coalesce(s.orchestrator_id,r.orchestrator_id)` + runActivity + `
 WHERE o.task_id IS NOT NULL OR (` + standaloneRun + `)
 )`

// ScopedRunKeysCTE selects session-owned, registration-owned, and standalone workflow run IDs for the bound root.
const ScopedRunKeysCTE = `task_runs(task_id,id) AS (
 SELECT o.task_id,r.id FROM task_members o
 JOIN sessions s ON s.orchestrator_id=o.owner_id JOIN workflow_runs r ON r.session_id=s.id
 UNION ALL
 SELECT o.task_id,r.id FROM task_members o JOIN workflow_runs r ON r.orchestrator_id=o.owner_id
 WHERE r.session_id IS NULL
 UNION ALL
 SELECT r.id,r.id FROM workflow_runs r WHERE r.id=` + rootTarget + ` AND ` + standaloneRun + `
 )`

// ScopedRunsCTE reads session-owned, registration-owned and standalone workflows through their indexed keys.
const ScopedRunsCTE = ScopedRunKeysCTE + `, runs AS (
 SELECT t.task_id,` + runColumns + runDetails + `
 FROM task_runs t JOIN workflow_runs r ON r.id=t.id` + runActivity + `
 )`

// Origin projections resolve the first usable direct origin without borrowing a child's project metadata.
const (
	directSessionOrigins = `SELECT s.orchestrator_id AS task_id,s.cwd,s.physical_cwd,s.git_common_dir,
 s.description,s.initiator,a.cursor,s.id
 FROM sessions s JOIN orchestrators o ON o.id=s.orchestrator_id AND o.parent_session_id IS NULL
 LEFT JOIN session_activity a ON a.session_id=s.id AND a.seq=1`
	directRunOrigins = `SELECT r.task_id,r.cwd,r.physical_cwd,r.git_common_dir,r.description,r.initiator,a.cursor,r.id
 FROM runs r LEFT JOIN session_activity a ON a.run_id=r.id AND a.revision=1 WHERE r.session_id IS NULL`
	firstOrigin = `), first_origin AS (
 SELECT *,row_number() OVER (PARTITION BY task_id ORDER BY cursor NULLS LAST,id) AS pos
 FROM origins WHERE physical_cwd<>''
 )`
	navigationPaths = `, navigation_roots AS (
 SELECT t.*,coalesce(t.physical_cwd,'')<>'' AS registered,
        CASE WHEN coalesce(t.physical_cwd,'')<>'' THEN coalesce(t.cwd,'') ELSE coalesce(f.cwd,'') END AS origin_cwd,
        coalesce(nullif(t.physical_cwd,''),f.physical_cwd,'') AS origin_physical_cwd,
        CASE WHEN coalesce(t.physical_cwd,'')<>'' THEN coalesce(t.git_common_dir,'')
            ELSE coalesce(f.git_common_dir,'') END AS origin_git_common_dir,
        coalesce(f.initiator,'') AS origin_initiator,coalesce(f.description,'') AS origin_description
 FROM roots t LEFT JOIN first_origin f ON f.task_id=t.id AND f.pos=1
 )`
)

// NavigationCTE selects the authoritative paths for every visible root.
const NavigationCTE = runsCTE + `, ` + VisibleRootsCTE + `, origins AS (` +
	directSessionOrigins + rootUnion + directRunOrigins + firstOrigin + navigationPaths

// SingleRootCTE selects the authoritative paths and runs for the one bound root.
const SingleRootCTE = RootSeedCTE + `, ` + ScopedOwnersCTE + `, ` + ScopedRunsCTE + `, ` +
	ScopedVisibleRootsCTE + `, origins AS (` + directSessionOrigins + ` WHERE s.orchestrator_id=` + rootTarget +
	rootUnion + directRunOrigins + firstOrigin + navigationPaths

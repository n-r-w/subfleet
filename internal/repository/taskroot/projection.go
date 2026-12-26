// Package taskroot owns the Workbench root membership and canonical origin SQL.
package taskroot

// RunsCTE resolves owned workflows and keeps ownerless runs addressable by their own IDs.
const RunsCTE = `runs AS (
 SELECT coalesce(o.task_id,r.id) AS task_id,r.id,r.workflow_id,r.session_id,r.stage_id,r.status,
        r.description,r.cwd,r.physical_cwd,r.git_common_dir,r.initiator,r.reason,r.revision,r.updated_at_ms,
        a.cursor,coalesce(e.to_stage_summary,e.from_stage_summary) AS stage_summary
 FROM workflow_runs r
 LEFT JOIN sessions s ON s.id=r.session_id
 LEFT JOIN task_owners o ON o.owner_id=coalesce(s.orchestrator_id,r.orchestrator_id)
 LEFT JOIN session_activity a ON a.run_id=r.id AND a.revision=r.revision
 LEFT JOIN workflow_events e ON e.run_id=r.id AND e.revision=r.revision
 WHERE o.task_id IS NOT NULL OR (r.session_id IS NULL AND r.orchestrator_id IS NULL)
)`

// VisibleRootsCTE selects standalone runs and registered roots with observable work or a managed chat.
const VisibleRootsCTE = `roots AS (
 SELECT o.id,o.initialized_at_ms,o.cwd,o.physical_cwd,o.git_common_dir,m.configuration,m.title,
        o.archived_at_ms,o.work_stage_id,0 AS standalone
 FROM orchestrators o LEFT JOIN managed_chats m ON m.orchestrator_id=o.id WHERE o.parent_session_id IS NULL
 AND (m.orchestrator_id IS NOT NULL
   OR EXISTS (SELECT 1 FROM sessions WHERE orchestrator_id=o.id)
   OR EXISTS (SELECT 1 FROM workflow_runs WHERE orchestrator_id=o.id)
   OR EXISTS (SELECT 1 FROM session_activity WHERE task_id=o.id AND call_id IS NOT NULL))
 UNION ALL
 SELECT id,created_at_ms,NULL,NULL,NULL,NULL,NULL,archived_at_ms,work_stage_id,1 FROM workflow_runs
 WHERE session_id IS NULL AND orchestrator_id IS NULL
 )`

// originsCTE resolves the first observable direct origin without mixing it with a child's Git metadata.
const originsCTE = `origins AS (
 SELECT s.orchestrator_id AS task_id,s.cwd,s.physical_cwd,s.git_common_dir,s.description,s.initiator,a.cursor,s.id
 FROM sessions s JOIN orchestrators o ON o.id=s.orchestrator_id AND o.parent_session_id IS NULL
 LEFT JOIN session_activity a ON a.session_id=s.id AND a.seq=1
 UNION ALL
 SELECT r.task_id,r.cwd,r.physical_cwd,r.git_common_dir,r.description,r.initiator,a.cursor,r.id
 FROM runs r LEFT JOIN session_activity a ON a.run_id=r.id AND a.revision=1 WHERE r.session_id IS NULL
 ), first_origin AS (
 SELECT *,row_number() OVER (PARTITION BY task_id ORDER BY cursor NULLS LAST,id) AS pos
 FROM origins WHERE physical_cwd<>''

 )`

// NavigationCTE selects the authoritative paths for every visible root.
const NavigationCTE = RunsCTE + `, ` + VisibleRootsCTE + `, ` + originsCTE + `,
 navigation_roots AS (
 SELECT t.*,coalesce(t.physical_cwd,'')<>'' AS registered,
        CASE WHEN coalesce(t.physical_cwd,'')<>'' THEN coalesce(t.cwd,'') ELSE coalesce(f.cwd,'') END AS origin_cwd,
        coalesce(nullif(t.physical_cwd,''),f.physical_cwd,'') AS origin_physical_cwd,
        CASE WHEN coalesce(t.physical_cwd,'')<>'' THEN coalesce(t.git_common_dir,'')
            ELSE coalesce(f.git_common_dir,'') END AS origin_git_common_dir,
        coalesce(f.initiator,'') AS origin_initiator,coalesce(f.description,'') AS origin_description
 FROM roots t LEFT JOIN first_origin f ON f.task_id=t.id AND f.pos=1
 )`

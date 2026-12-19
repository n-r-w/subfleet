package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// A standalone run without a registration predates owner tracking. Its own
// ID remains addressable, even when there was no workflow event journal yet.
const taskRuns = `runs AS (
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

const runOrder = `(status='` + workflow.Active + `') DESC, (session_id IS NULL) DESC,
 updated_at_ms DESC, cursor DESC, id`

// Match delegation.View.Current before applying a version-matched live fault.
const pendingFollowup = `s.attempt_id>1 AND s.outcome IS NOT NULL AND a.stopped_by IS NULL
 AND a.phase IN ('` + string(execution.Preparing) + `','` + string(execution.Dispatching) + `','` +
	string(execution.Queued) + `')`

// The first observable direct origin is only a grouping hint. Do not mix the
// registration's directory with a child's Git metadata or use nested worktrees.
const taskNavigation = `, ` + taskRuns + `,
 members AS (
 SELECT o.task_id, count(*) FILTER (WHERE coalesce(fo.status IN ` + activeStatuses + `,
        s.status IN ` + activeStatuses + ` OR (` + pendingFollowup + `))) AS active,
        max(s.updated_at_ms) AS updated
 FROM task_owners o JOIN sessions s ON s.orchestrator_id=o.owner_id
 LEFT JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id
 ` + faultOverrideJoin + `
 GROUP BY o.task_id
 ), origins AS (
 SELECT s.orchestrator_id AS task_id,s.cwd,s.physical_cwd,s.git_common_dir,s.description,s.initiator,a.cursor,s.id
 FROM sessions s JOIN orchestrators o ON o.id=s.orchestrator_id AND o.parent_session_id IS NULL
 LEFT JOIN session_activity a ON a.session_id=s.id AND a.seq=1
 UNION ALL
 SELECT r.task_id,r.cwd,r.physical_cwd,r.git_common_dir,r.description,r.initiator,a.cursor,r.id
 FROM runs r LEFT JOIN session_activity a ON a.run_id=r.id AND a.revision=1 WHERE r.session_id IS NULL
 ), first_origin AS (
 SELECT *,row_number() OVER (PARTITION BY task_id ORDER BY cursor NULLS LAST,id) AS pos
 FROM origins WHERE physical_cwd<>''
 ), progress AS (
 SELECT *,row_number() OVER (PARTITION BY task_id ORDER BY ` + runOrder + `) AS pos,
        max(updated_at_ms) OVER (PARTITION BY task_id) AS updated
 FROM runs
 ), roots AS (
 SELECT o.id,o.initialized_at_ms,o.cwd,o.physical_cwd,o.git_common_dir,m.configuration,m.title
 FROM orchestrators o LEFT JOIN managed_chats m ON m.orchestrator_id=o.id WHERE o.parent_session_id IS NULL
 UNION ALL
 SELECT id,created_at_ms,NULL,NULL,NULL,NULL,NULL FROM workflow_runs
 WHERE session_id IS NULL AND orchestrator_id IS NULL
 )
 SELECT t.id,t.configuration,t.title,coalesce(t.physical_cwd,'')<>'',
        CASE WHEN coalesce(t.physical_cwd,'')<>'' THEN coalesce(t.cwd,'') ELSE coalesce(f.cwd,'') END,
        coalesce(nullif(t.physical_cwd,''),f.physical_cwd,''),
        CASE WHEN coalesce(t.physical_cwd,'')<>'' THEN coalesce(t.git_common_dir,'')
            ELSE coalesce(f.git_common_dir,'') END,
        coalesce(f.initiator,''),coalesce(f.description,''),coalesce(m.active,0),
        coalesce(x.created_at_ms,a.created_at_ms,
                 max(t.initialized_at_ms,coalesce(m.updated,0),coalesce(p.updated,0))) AS latest,
        coalesce(a.cursor,0) AS boundary,
        coalesce(p.id,''),coalesce(p.workflow_id,''),coalesce(p.stage_id,''),coalesce(p.status,''),
        coalesce(p.description,''),coalesce(p.cwd,''),coalesce(p.physical_cwd,''),p.stage_summary,p.session_id,p.reason,
        coalesce(p.revision,0),coalesce(c.status,''),coalesce(c.revision,0),coalesce(c.attempt_id,0),
 coalesce(c.diagnostic,''),coalesce(c.blocked,0),coalesce(a1.delivery,''),a1.outcome,
 coalesce(o.managed_epoch,0),EXISTS(SELECT 1 FROM managed_calls w
 WHERE w.owner=t.id AND w.attempt_id=c.attempt_id AND ` + outstandingWait + `)
 FROM roots t LEFT JOIN members m ON m.task_id=t.id
 LEFT JOIN orchestrators o ON o.id=t.id
 LEFT JOIN managed_conversations c ON c.owner=t.id
 LEFT JOIN managed_attempts a1 ON a1.owner=t.id AND a1.id=c.attempt_id
 LEFT JOIN session_activity a ON a.cursor=(SELECT max(cursor) FROM session_activity WHERE task_id=t.id)
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN first_origin f ON f.task_id=t.id AND f.pos=1
 LEFT JOIN progress p ON p.task_id=t.id AND p.pos=1
 WHERE (t.configuration IS NOT NULL OR m.task_id IS NOT NULL OR p.task_id IS NOT NULL OR a.call_id IS NOT NULL)`

// ListTaskRows reads only the metadata needed to search, group and slice the navigation list.
func (s *Service) ListTaskRows(ctx context.Context, faults []webmonitor.FaultOverride) ([]webmonitor.TaskRow, error) {
	cte, args := buildFaultOverridesCTE(faults)
	rows, err := s.reader.QueryContext(
		ctx,
		`WITH `+cte+taskNavigation+` ORDER BY latest DESC,boundary DESC,t.id`,
		args...)
	if err != nil {
		return nil, fmt.Errorf("query tasks: %w", err)
	}
	return scanTasks(rows)
}

func scanTasks(rows *sql.Rows) (_ []webmonitor.TaskRow, err error) {
	defer func() { err = errors.Join(err, rows.Close()) }()
	var tasks []webmonitor.TaskRow
	for rows.Next() {
		var row webmonitor.TaskRow
		var latest int64
		var state chat.State

		var run webmonitor.RunRow
		if err = rows.Scan(
			&row.ID,
			&row.Configuration,
			&row.Title,
			&row.Registered,
			&row.CWD,
			&row.PhysicalCWD,
			&row.GitCommonDir,
			&row.Initiator,
			&row.Description,
			&row.ActiveCount,
			&latest,
			&row.Cursor,
			&run.ID,
			&run.WorkflowID,
			&run.StageID,
			&run.Status,
			&run.Description,
			&run.CWD,
			&run.PhysicalCWD,
			&run.StageSummary,
			&run.SessionID,
			&run.Reason,
			&run.Revision,
			&state.Status,
			&state.Version.Revision,
			&state.Version.AttemptID,
			&state.Diagnostic,
			&state.Blocked,
			&state.Delivery,
			&state.Outcome,
			&state.Epoch, &row.Waiting,
		); err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		if state.Status != "" {
			state.ID = row.ID
			row.Chat = mo.Some(state)
		}
		row.LatestActivityAt = time.UnixMilli(latest).UTC()
		row.Workflow = mo.TupleToOption(run, run.ID != "")
		tasks = append(tasks, row)
	}
	return tasks, rows.Err()
}

// ReadTask pins the activity high-water mark, current tree, workflows and timeline to one read transaction.
func (s *Service) ReadTask(
	ctx context.Context,
	query webmonitor.TaskRead,
) (_ webmonitor.TaskRecord, _ bool, err error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelDefault,
		ReadOnly:  true,
	})
	if err != nil {
		return webmonitor.TaskRecord{}, false, err
	}
	defer func() {
		if rb := tx.Rollback(); rb != nil && !errors.Is(rb, sql.ErrTxDone) {
			err = errors.Join(err, rb)
		}
	}()
	cte, args := buildFaultOverridesCTE(query.Faults)
	rows, err := tx.QueryContext(ctx, `WITH `+cte+taskNavigation+` AND t.id=?`, append(args, query.ID)...)
	if err != nil {
		return webmonitor.TaskRecord{}, false, fmt.Errorf("query task: %w", err)
	}
	tasks, err := scanTasks(rows)
	if err != nil || len(tasks) == 0 {
		return webmonitor.TaskRecord{}, false, err
	}
	if state, ok := tasks[0].Chat.Get(); ok {
		if readErr := viewrow.Controls(ctx, tx, &state); readErr != nil {
			return webmonitor.TaskRecord{}, false, readErr
		}
		tasks[0].Chat = mo.Some(state)
	}
	sessions, err := taskSessions(ctx, tx, query.ID)
	if err != nil {
		return webmonitor.TaskRecord{}, false, err
	}
	runs, err := taskWorkflows(ctx, tx, query.ID)
	if err != nil {
		return webmonitor.TaskRecord{}, false, err
	}
	timeline, more, err := taskTimeline(ctx, tx, query)
	if err != nil {
		return webmonitor.TaskRecord{}, false, err
	}
	return webmonitor.TaskRecord{
		Task:      tasks[0],
		Sessions:  sessions,
		Workflows: runs,
		Timeline:  timeline,
		HasMore:   more,
	}, true, nil
}

func taskWorkflows(ctx context.Context, tx *sql.Tx, id string) (_ []webmonitor.RunRow, err error) {
	const query = `WITH ` + taskRuns + ` SELECT id,workflow_id,stage_id,status,description,cwd,physical_cwd,
 stage_summary,session_id,reason,revision FROM runs WHERE task_id=? ORDER BY ` + runOrder
	rows, err := tx.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("query task workflows: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var runs []webmonitor.RunRow
	for rows.Next() {
		var run webmonitor.RunRow
		if err = rows.Scan(
			&run.ID,
			&run.WorkflowID,
			&run.StageID,
			&run.Status,
			&run.Description,
			&run.CWD,
			&run.PhysicalCWD,
			&run.StageSummary,
			&run.SessionID,
			&run.Reason,
			&run.Revision,
		); err != nil {
			return nil, fmt.Errorf("scan task workflow: %w", err)
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

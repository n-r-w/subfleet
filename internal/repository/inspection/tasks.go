package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// runOrder sorts active and standalone workflow runs ahead of older or delegated runs.
const runOrder = `(status='` + workflow.Active + `') DESC, (session_id IS NULL) DESC,
 updated_at_ms DESC, cursor DESC, id`

// taskMembers aggregates session status after joining the selected ownership scope.
const taskMembers = `,
 members AS (
 SELECT o.task_id, count(*) FILTER (WHERE ` + sessionActive + `) AS active,
        max(s.updated_at_ms) AS updated
 ` + statusSource + `
 JOIN `

// taskNavigation projects root metadata from the chosen owner and navigation scopes,
// keeping the summary workflow scoped to root and standalone runs while preserving
// latest activity timestamps across delegated workflow updates.
func taskNavigation(navigation, members string) string {
	return `, ` + navigation + taskMembers + members + ` o ON s.orchestrator_id=o.owner_id
 GROUP BY o.task_id
 ), run_updates AS (
 SELECT task_id, max(updated_at_ms) AS updated
 FROM runs
 GROUP BY task_id
 ), progress AS (
 SELECT *,row_number() OVER (PARTITION BY task_id ORDER BY ` + runOrder + `) AS pos
 FROM runs
 WHERE session_id IS NULL
 )
 SELECT t.id,t.configuration,t.title,t.registered,t.origin_cwd,t.origin_physical_cwd,t.origin_git_common_dir,
        t.origin_initiator,t.origin_description,coalesce(m.active,0),t.initialized_at_ms,t.archived_at_ms,
        coalesce(x.created_at_ms,a.created_at_ms,
                 max(t.initialized_at_ms,coalesce(m.updated,0),coalesce(ru.updated,0))) AS latest,
        coalesce(a.cursor,0) AS boundary,
        coalesce(p.id,''),coalesce(p.workflow_id,''),coalesce(p.stage_id,''),coalesce(p.status,''),
        coalesce(p.description,''),coalesce(p.cwd,''),coalesce(p.physical_cwd,''),p.stage_summary,p.session_id,p.reason,
        coalesce(p.revision,0),coalesce(c.status,''),coalesce(c.revision,0),coalesce(c.attempt_id,0),
 coalesce(c.diagnostic,''),coalesce(c.launch_failed,0),
 coalesce(nullif(a1.delivery,'returned'),''),nullif(a1.outcome,'returned'),
 CASE WHEN a1.outcome='returned' THEN NULL ELSE a1.stopped_by END,
 coalesce(o.managed_epoch,0),o.worktree_id,EXISTS(SELECT 1 FROM managed_calls w
 WHERE w.owner=t.id AND w.attempt_id=c.attempt_id AND ` + outstandingWait + `),
 ` + admittedOperationIDSubquery("t.id", chat.Compact) + `,
 ` + admittedOperationIDSubquery("t.id", chat.Native) + `,
 ws.id,coalesce(ws.name,''),coalesce(ws.category,''),coalesce(ws.sort_order,0)
 FROM navigation_roots t LEFT JOIN members m ON m.task_id=t.id
 LEFT JOIN orchestrators o ON o.id=t.id
 LEFT JOIN managed_conversations c ON c.owner=t.id
 LEFT JOIN managed_attempts a1 ON a1.owner=t.id AND a1.id=c.attempt_id
 LEFT JOIN session_activity a ON a.cursor=(SELECT max(cursor) FROM session_activity WHERE task_id=t.id)
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN run_updates ru ON ru.task_id=t.id
 LEFT JOIN progress p ON p.task_id=t.id AND p.pos=1
 LEFT JOIN work_stages ws ON ws.id=t.work_stage_id`
}

// admittedOperationIDSubquery locates one active managed operation of the given kind for an owner expression.
func admittedOperationIDSubquery(ownerExpr, kind string) string {
	return `(SELECT op.id FROM managed_operations op WHERE op.owner=` + ownerExpr +
		` AND op.disposition='` + chat.Admitted + `' AND op.kind='` + kind + `' LIMIT 1)`
}

// attachActiveNative populates state.Active when an admitted native command operation ID is present.
func attachActiveNative(state *chat.State, nativeID mo.Option[string]) {
	if id, ok := nativeID.Get(); ok {
		state.Active = mo.Some(chat.Action{
			Binding:            mo.None[chat.PromptBinding](),
			Images:             nil,
			ID:                 id,
			Kind:               chat.Native,
			Text:               "",
			AttemptID:          0,
			CapabilityRevision: 0,
		})
	}
}

// ListTaskRows reads only the metadata needed to search, group and slice the navigation list.
func (s *Service) ListTaskRows(
	ctx context.Context,
	faults []webmonitor.FaultOverride,
) (webmonitor.TaskNavigation, error) {
	var navigation webmonitor.TaskNavigation
	err := s.withReadSnapshot(ctx, func(read *readSnapshot) error {
		cte, args := buildFaultOverridesCTE(faults)
		rows, err := read.tx.QueryContext(
			ctx,
			`WITH `+cte+taskNavigation(taskroot.NavigationCTE, "task_owners"),
			args...)
		if err != nil {
			return fmt.Errorf("query tasks: %w", err)
		}
		navigation.Tasks, err = scanTasks(rows)
		if err != nil {
			return err
		}
		navigation.Registry, err = read.ReadCheckoutRegistry(ctx, "")
		if err != nil {
			return err
		}
		navigation.GroupMemberships, err = workspacetx.LoadProjectGroupMembershipsTx(ctx, read.tx)
		return err
	})
	return navigation, err
}

// scanTasks decodes navigation rows returned by taskNavigation queries.
func scanTasks(rows *sql.Rows) (_ []webmonitor.TaskRow, err error) {
	defer func() { err = errors.Join(err, rows.Close()) }()
	var tasks []webmonitor.TaskRow
	for rows.Next() {
		var row webmonitor.TaskRow
		var created, latest int64
		var archived sql.NullInt64
		var state chat.State
		var nativeID mo.Option[string]
		var stageID sql.NullString
		var stage workstage.Stage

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
			&created,
			&archived,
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
			&state.LaunchFailed,
			&state.Delivery,
			&state.Outcome,
			&state.StoppedBy,
			&state.Epoch, &row.WorktreeID, &row.Waiting, &state.Compaction, &nativeID,
			&stageID, &stage.Name, &stage.Category, &stage.SortOrder,
		); err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		attachActiveNative(&state, nativeID)
		if state.Status != "" {
			state.ID = row.ID
			row.Chat = mo.Some(state)
		}
		stage.ID = stageID.String
		row.WorkStage = mo.TupleToOption(stage, stageID.Valid)
		row.ArchivedAt = mo.TupleToOption(time.UnixMilli(archived.Int64).UTC(), archived.Valid)
		row.CreatedAt = time.UnixMilli(created).UTC()
		row.LatestActivityAt = time.UnixMilli(latest).UTC()
		row.Workflow = mo.TupleToOption(run, run.ID != "")
		tasks = append(tasks, row)
	}
	return tasks, rows.Err()
}

// ReadTask reads task metadata, the unfiltered session tree, and workflow runs in the pinned snapshot.
func (s *readSnapshot) ReadTask(
	ctx context.Context,
	query webmonitor.TaskRead,
) (_ webmonitor.TaskRecord, _ bool, err error) {
	tx := s.tx
	cte, args := buildFaultOverridesCTE(query.Faults)
	rows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE `+cte+taskNavigation(taskroot.SingleRootCTE, "task_members"),
		append(args, query.ID)...)
	if err != nil {
		return webmonitor.TaskRecord{}, false, fmt.Errorf("query task: %w", err)
	}
	tasks, err := scanTasks(rows)
	if err != nil || len(tasks) == 0 {
		return webmonitor.TaskRecord{}, false, err
	}
	var backend mo.Option[config.Backend]
	if state, ok := tasks[0].Chat.Get(); ok {
		var readErr error
		backend, readErr = viewrow.Controls(ctx, tx, &state)
		if readErr != nil {
			return webmonitor.TaskRecord{}, false, readErr
		}
		tasks[0].Chat = mo.Some(state)
	}
	sessions, err := s.taskSessions(ctx, query.ID)
	if err != nil {
		return webmonitor.TaskRecord{}, false, err
	}
	runs, err := taskWorkflows(ctx, tx, query.ID)
	if err != nil {
		return webmonitor.TaskRecord{}, false, err
	}
	return webmonitor.TaskRecord{
		Task:      tasks[0],
		Backend:   backend,
		Sessions:  sessions,
		Workflows: runs,
	}, true, nil
}

// taskWorkflows lists all workflow runs associated with task id in runOrder.
func taskWorkflows(ctx context.Context, tx *sql.Tx, id string) (_ []webmonitor.RunRow, err error) {
	const query = `WITH RECURSIVE ` + taskroot.RootSeedCTE + `, ` + taskroot.ScopedOwnersCTE + `, ` +
		taskroot.ScopedRunsCTE + `
 SELECT id,workflow_id,stage_id,status,description,cwd,physical_cwd,stage_summary,session_id,reason,revision
 FROM runs ORDER BY ` + runOrder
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

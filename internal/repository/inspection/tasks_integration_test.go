//go:build integration

package inspection_test

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestListTaskRowsHydratesAdmittedNativeAction verifies navigation rows populate State.Active while a native
// command is admitted and clear it once the operation completes.
func TestListTaskRowsHydratesAdmittedNativeAction(t *testing.T) {
	t.Parallel()
	// Arrange a ready managed chat with an admitted standalone native command operation.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,managed_epoch)
 VALUES ('chat-native','tok',1,1);
 INSERT INTO managed_chats(orchestrator_id,configuration,title,controls)
 VALUES ('chat-native','coding','Run command','{}');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES ('chat-native','{}',1,0,'` + chat.Ready + `');
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,disposition)
 VALUES ('op-native','` + chat.Native + `','chat-native','d','chat-native',1,'` + chat.Admitted + `')`
		_, err := tx.ExecContext(ctx, fixture)
		return err
	}))
	repo := inspection.New(db.Reader)

	// Act by reading navigation rows while the native operation is admitted.
	nav, err := repo.ListTaskRows(ctx, nil)
	require.NoError(t, err)

	// Assert the ready chat reports active work via State.Active.
	require.Len(t, nav.Tasks, 1)
	state, ok := nav.Tasks[0].Chat.Get()
	require.True(t, ok)
	require.True(t, state.HasWork())
	require.True(t, state.Active.IsSome())
	require.Equal(t, "op-native", state.Active.MustGet().ID)
	require.Equal(t, chat.Native, state.Active.MustGet().Kind)

	// Act by settling the native operation and reading navigation rows again.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE managed_operations SET disposition='completed' WHERE id='op-native'`)
		return err
	}))
	nav, err = repo.ListTaskRows(ctx, nil)
	require.NoError(t, err)

	// Assert the settled ready chat no longer reports active work.
	require.Len(t, nav.Tasks, 1)
	state, ok = nav.Tasks[0].Chat.Get()
	require.True(t, ok)
	require.False(t, state.HasWork())
	require.True(t, state.Active.IsNone())
}

// TestTaskNavigationWorkflowScope verifies task summary workflows stay scoped to root and standalone runs
// while delegated runs still update task activity timestamps and appear in task workflow inventories.
func TestTaskNavigationWorkflowScope(t *testing.T) {
	t.Parallel()
	// Arrange three tasks: one with only a delegated active run, one with an exited root run plus an active
	// delegated run, and one with both an active root run and a newer active delegated run.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `
 INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd) VALUES
  ('delegated-only','tok-1',10,'/repo','/repo'),
  ('exited-root','tok-2',10,'/repo','/repo'),
  ('active-root','tok-3',10,'/repo','/repo');
 INSERT INTO sessions(
  id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
  status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
  last_activity_at_ms,launch_settings_json,driver_launch_json
 ) VALUES
  ('sf-del','delegated-only','sf-1','coder','pi','pi','orchestrator','/repo','/repo','sub',
   'running',1,0,'pi','1',20,20,20,'{}','{}'),
  ('sf-sub','exited-root','sf-1','coder','pi','pi','orchestrator','/repo','/repo','sub',
   'running',1,0,'pi','1',20,20,20,'{}','{}'),
  ('sf-other','active-root','sf-1','coder','pi','pi','orchestrator','/repo','/repo','sub',
   'running',1,0,'pi','1',20,20,20,'{}','{}');
 INSERT INTO workflow_runs(
  id,workflow_id,session_id,orchestrator_id,initiator,cwd,physical_cwd,definition_json,route_json,
  visited_json,stage_id,revision,status,created_at_ms,updated_at_ms
 ) VALUES
  ('run-del','subagent-coding','sf-del',NULL,'orchestrator','/repo','/repo',
   '{}','[]','{}','implement',1,'active',50,500),
  ('run-root-exited','coding',NULL,'exited-root','orchestrator','/repo','/repo',
   '{}','[]','{}','done',2,'exited',40,200),
  ('run-sub-active','subagent-coding','sf-sub',NULL,'orchestrator','/repo','/repo',
   '{}','[]','{}','implement',1,'active',60,600),
  ('run-root-active','coding',NULL,'active-root','orchestrator','/repo','/repo',
   '{}','[]','{}','implement',1,'active',70,300),
  ('run-other-active','subagent-coding','sf-other',NULL,'orchestrator','/repo','/repo',
   '{}','[]','{}','implement',1,'active',80,700);`
		_, execErr := tx.ExecContext(ctx, fixture)
		return execErr
	}))
	repo := inspection.New(db.Reader)

	// Act by listing navigation rows across all three tasks.
	nav, err := repo.ListTaskRows(ctx, nil)
	require.NoError(t, err)
	byID := make(map[string]webmonitor.TaskRow, len(nav.Tasks))
	for _, row := range nav.Tasks {
		byID[row.ID] = row
	}

	// Assert delegated runs never populate the summary workflow while still advancing latest activity.
	delegated := byID["delegated-only"]
	require.True(t, delegated.Workflow.IsNone())
	require.Equal(t, time.UnixMilli(500).UTC(), delegated.LatestActivityAt)

	exited := byID["exited-root"]
	require.True(t, exited.Workflow.IsSome())
	require.Equal(t, "run-root-exited", exited.Workflow.MustGet().ID)
	const exitedStatus = "exited"
	require.Equal(t, exitedStatus, exited.Workflow.MustGet().Status)
	require.True(t, exited.Workflow.MustGet().SessionID.IsNone())
	require.Equal(t, time.UnixMilli(600).UTC(), exited.LatestActivityAt)

	active := byID["active-root"]
	require.True(t, active.Workflow.IsSome())
	require.Equal(t, "run-root-active", active.Workflow.MustGet().ID)
	require.Equal(t, workflow.Active, active.Workflow.MustGet().Status)
	require.True(t, active.Workflow.MustGet().SessionID.IsNone())
	require.Equal(t, time.UnixMilli(700).UTC(), active.LatestActivityAt)

	// Act by reading single-task snapshots for the delegated-only and exited-root tasks.
	var delegatedSnap, exitedSnap webmonitor.TaskRecord
	var delegatedFound, exitedFound bool
	require.NoError(t, repo.WithReadSnapshot(ctx, func(read webmonitor.SessionReadSnapshot) error {
		var readErr error
		delegatedSnap, delegatedFound, readErr = read.ReadTask(ctx, webmonitor.TaskRead{
			ID:     "delegated-only",
			Faults: nil,
		})
		if readErr != nil {
			return readErr
		}
		exitedSnap, exitedFound, readErr = read.ReadTask(ctx, webmonitor.TaskRead{
			ID:     "exited-root",
			Faults: nil,
		})
		return readErr
	}))

	// Assert single-task reads match list summary scoping while keeping delegated runs in Workflows.
	require.True(t, delegatedFound)
	require.True(t, delegatedSnap.Task.Workflow.IsNone())
	require.Equal(t, time.UnixMilli(500).UTC(), delegatedSnap.Task.LatestActivityAt)
	require.Len(t, delegatedSnap.Workflows, 1)
	require.Equal(t, "run-del", delegatedSnap.Workflows[0].ID)

	require.True(t, exitedFound)
	require.True(t, exitedSnap.Task.Workflow.IsSome())
	require.Equal(t, "run-root-exited", exitedSnap.Task.Workflow.MustGet().ID)
	require.Equal(t, time.UnixMilli(600).UTC(), exitedSnap.Task.LatestActivityAt)
	require.Len(t, exitedSnap.Workflows, 2)
}

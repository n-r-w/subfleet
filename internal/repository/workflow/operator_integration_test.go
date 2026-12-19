//go:build integration

package workflow

import (
	"database/sql"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestRunWindow checks the cutoff and tie order without loading private payloads or applying the session cap.
func TestRunWindow(t *testing.T) {
	t.Parallel()
	// Arrange an older active run, tied changes, 21 recent closures and neighboring projects.
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const seed = `WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i<21)
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms)
 SELECT key,'test','orchestrator',path,path,'invalid','invalid','invalid','stage',1,state,0,changed FROM (
 SELECT 'old' key,'/p' path,'active' state,0 changed
 UNION ALL SELECT 'b','/p','active',1 UNION ALL SELECT 'a','/p/sub','active',1
 UNION ALL SELECT 'expired','/p','exited',99 UNION ALL SELECT 'neighbor','/p2','active',101
 UNION ALL SELECT printf('recent%02d',i),'/p','exited',99+i FROM ids)`
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), seed)
		return err
	}))
	var scope operator.Scope
	scope.Root = mo.Some("/p")
	// Act with a fixed cutoff at the oldest included closure.
	runs, err := New(db).ListOperatorRuns(t.Context(), scope, time.UnixMilli(100))
	// Assert active first, then all eligible closures in descending change order.
	require.NoError(t, err)
	require.Len(t, runs, 24)
	require.Equal(t, "a", runs[0].RunID)
	require.Equal(t, "b", runs[1].RunID)
	require.Equal(t, "old", runs[2].RunID)
	require.Equal(t, "recent21", runs[3].RunID)
	require.Equal(t, "recent01", runs[23].RunID)
}

// TestRunEventsHistory verifies persisted transition history for both standalone and delegated runs.
func TestRunEventsHistory(t *testing.T) {
	t.Parallel()

	// Arrange a migrated SQLite store with a two-stage workflow definition and a replacement definition.
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := New(db)
	mainDef, err := workflow.Compile(
		"analysis",
		"Analyze code",
		mo.None[string](),
		[]workflow.Stage{
			{
				ID:          "discover",
				Goal:        "Find files",
				Description: mo.Some("Inspect codebase"),
				Prompt:      "p1",
				Initial:     true,
				Final:       false,
				Outgoing:    nil,
			},
			{
				ID:          "deliver",
				Goal:        "Write answer",
				Description: mo.None[string](),
				Prompt:      "p2",
				Initial:     false,
				Final:       true,
				Outgoing:    nil,
			},
		},
		[]workflow.Transition{
			{
				From: "discover",
				To:   "deliver",
				Type: "advance",
				Grounds: []workflow.Ground{
					{ID: "verified", When: "Evidence confirmed"},
					{ID: "blocked", When: "Cannot proceed"},
				},
			},
		},
	)
	require.NoError(t, err)
	nextDef, err := workflow.Compile(
		"followup",
		"Follow up",
		mo.None[string](),
		[]workflow.Stage{
			{
				ID:          "start",
				Goal:        "Begin follow-up",
				Description: mo.None[string](),
				Prompt:      "p3",
				Initial:     true,
				Final:       true,
				Outgoing:    nil,
			},
		},
		nil,
	)
	require.NoError(t, err)
	origin := delegation.Origin{
		Initiator:    "orchestrator",
		CWD:          "/repo",
		PhysicalCWD:  "/repo",
		GitCommonDir: mo.None[string](),
	}

	// Act: create a standalone run, advance it with a ground and basis, then replace it and exit the successor.
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(
			t.Context(),
			`INSERT INTO orchestrators(id, token_hash, initialized_at_ms) VALUES ('orch-1', 'h1', 0)`,
		)
		return execErr
	}))
	owner := usecase.Owner{
		SessionID:      mo.None[string](),
		OrchestratorID: mo.Some("orch-1"),
	}
	standalone := mainDef.Start()
	standalone.TaskDescription = "Analyze auth module"
	record := usecase.Record{
		Origin: origin,
		Run:    standalone,
	}
	activation := workflow.NewStartEvent(standalone, workflow.EventActivate)

	// Act with a journal entry referencing an absent run.
	invalid := activation
	invalid.RunID = "missing"
	created, err := repo.Create(t.Context(), owner, record, usecase.Change{
		CallID:   mo.None[string](),
		Event:    invalid,
		Resident: false,
	})
	// Assert the failed journal write also rolls back the run, allowing a retry.
	require.Error(t, err)
	require.False(t, created)

	// Arrange a storage rejection after the canonical standalone event has been written.
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(t.Context(), `CREATE TRIGGER reject_reference BEFORE INSERT ON session_activity
 WHEN NEW.session_id IS NULL BEGIN SELECT RAISE(ABORT,'reference rejected'); END`)
		return execErr
	}))

	// Act with the correct activation but a failed task activity reference.
	created, err = repo.Create(t.Context(), owner, record, usecase.Change{
		CallID:   mo.None[string](),
		Event:    activation,
		Resident: false,
	})
	// Assert both the run and its canonical event roll back, allowing exactly the same activation below.
	require.ErrorContains(t, err, "reference rejected")
	require.False(t, created)
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(t.Context(), `DROP TRIGGER reject_reference`)
		return execErr
	}))

	// Act by persisting the correct activation with its run.
	created, err = repo.Create(t.Context(), owner, record, usecase.Change{
		CallID:   mo.None[string](),
		Event:    activation,
		Resident: false,
	})
	require.NoError(t, err)
	require.True(t, created)

	fromStage := standalone.Stage()
	_, err = standalone.Move("deliver", "Checked all files", mo.Some("verified"))
	require.NoError(t, err)
	saved, err := repo.Save(
		t.Context(),
		owner,
		usecase.Record{
			Origin: origin,
			Run:    standalone,
		},
		usecase.Change{
			CallID:   mo.None[string](),
			Event:    workflow.NewTransitionEvent(standalone, fromStage),
			Resident: false,
		},
		mo.None[workflow.Run](),
	)
	require.NoError(t, err)
	require.True(t, saved)

	successor, err := standalone.Replace(nextDef, mo.Some("Follow up auth module"))
	require.NoError(t, err)
	saved, err = repo.Save(
		t.Context(),
		owner,
		usecase.Record{
			Origin: origin,
			Run:    standalone,
		},
		usecase.Change{
			CallID:   mo.None[string](),
			Event:    workflow.NewReplaceEvent(standalone, successor),
			Resident: false,
		},
		mo.Some(successor),
	)
	require.NoError(t, err)
	require.True(t, saved)

	require.NoError(t, successor.Exit("All done"))
	saved, err = repo.Save(
		t.Context(),
		owner,
		usecase.Record{
			Origin: origin,
			Run:    successor,
		},
		usecase.Change{
			CallID:   mo.None[string](),
			Event:    workflow.NewExitEvent(successor),
			Resident: false,
		},
		mo.None[workflow.Run](),
	)
	require.NoError(t, err)
	require.True(t, saved)

	// Act: list runs through the Operator query.
	runs, err := repo.ListOperatorRuns(t.Context(), operator.Scope{}, time.Unix(0, 0))
	require.NoError(t, err)

	// Assert both runs carry their complete chronological event history, orchestrator ID, and descriptions.
	byID := make(map[string]operator.RunRecord, len(runs))
	for _, r := range runs {
		byID[r.RunID] = r
	}
	orig := byID[standalone.ID]
	require.Equal(t, mo.Some("orch-1"), orig.OrchestratorID)
	require.Equal(t, mo.Some("Analyze auth module"), orig.Description)
	require.Equal(t, mo.Some("Write answer"), orig.StageSummary)
	require.Len(t, orig.Events, 3)
	activation.CreatedAt = activation.CreatedAt.Truncate(time.Millisecond)
	require.Equal(t, activation, orig.Events[0])
	require.Equal(t, workflow.EventActivate, orig.Events[0].Kind)
	require.Equal(t, mo.Some(workflow.StageRef{
		ID:      "discover",
		Summary: "Inspect codebase",
	}), orig.Events[0].To)
	require.Equal(t, workflow.EventTransition, orig.Events[1].Kind)
	require.Equal(t, mo.Some(workflow.StageRef{
		ID:      "discover",
		Summary: "Inspect codebase",
	}), orig.Events[1].From)
	require.Equal(t, mo.Some(workflow.StageRef{
		ID:      "deliver",
		Summary: "Write answer",
	}), orig.Events[1].To)
	require.Equal(t, mo.Some("verified"), orig.Events[1].Ground)
	require.Equal(t, mo.Some("Checked all files"), orig.Events[1].Basis)
	require.Equal(t, workflow.EventReplace, orig.Events[2].Kind)
	require.Equal(t, mo.Some(successor.ID), orig.Events[2].SuccessorID)
	require.Equal(t, mo.Some("followup"), orig.Events[2].SuccessorWorkflow)
	require.Equal(t, mo.Some(workflow.StageRef{
		ID:      "start",
		Summary: "Begin follow-up",
	}), orig.Events[2].SuccessorStage)

	succ := byID[successor.ID]
	require.Equal(t, mo.Some("orch-1"), succ.OrchestratorID)
	require.Equal(t, mo.Some("Follow up auth module"), succ.Description)
	require.Equal(t, mo.Some("Begin follow-up"), succ.StageSummary)
	require.Len(t, succ.Events, 2)
	require.Equal(t, workflow.EventActivate, succ.Events[0].Kind)
	require.Equal(t, workflow.EventExit, succ.Events[1].Kind)
	require.Equal(t, mo.Some("All done"), succ.Events[1].Reason)
}

// TestListOperatorRunsChainVisibility verifies delegated workflow runs inherit visibility from ancestor repositories.
func TestListOperatorRunsChainVisibility(t *testing.T) {
	t.Parallel()

	// Arrange root orch-a in /repo-a -> sf-1 in /repo-b (delegated wf-b) -> orch-b -> sf-2 in /repo-c (delegated wf-c).
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		const seed = `
INSERT INTO orchestrators
 (id, token_hash, parent_session_id, initialized_at_ms, last_local_seq, cwd, physical_cwd, git_common_dir)
 VALUES ('orch-a', 'h-a', NULL, 1, 0, '/repo-a', '/repo-a', '/repo-a/.git');
INSERT INTO sessions (
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,git_common_dir,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,last_turn_at_ms,launch_settings_json,driver_launch_json
) VALUES (
 'sf-1','orch-a','sf-1','analyst','pi','pi-rpc','orchestrator','/repo-b','/repo-b','/repo-b/.git',
 'child','running',NULL,1,1,'h','1.0',100,100,100,100,'{}','{}'
);
INSERT INTO orchestrators
 (id, token_hash, parent_session_id, initialized_at_ms, last_local_seq, cwd, physical_cwd, git_common_dir)
 VALUES ('orch-b', 'h-b', 'sf-1', 1, 0, NULL, NULL, NULL);
INSERT INTO sessions (
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,git_common_dir,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,last_turn_at_ms,launch_settings_json,driver_launch_json
) VALUES (
 'sf-2','orch-b','sf-2','extractor','pi','pi-rpc','investigator','/repo-c','/repo-c','/repo-c/.git',
 'grandchild','running',NULL,1,1,'h','1.0',200,200,200,200,'{}','{}'
);
INSERT INTO workflow_runs (
 id,workflow_id,session_id,orchestrator_id,initiator,cwd,physical_cwd,git_common_dir,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms
) VALUES
 ('wf-b','subagent-analysis','sf-1',NULL,'orchestrator','/repo-b','/repo-b','/repo-b/.git',
  '{}','[]','{}','stage',1,'active',100,100),
 ('wf-c','subagent-extract','sf-2',NULL,'investigator','/repo-c','/repo-c','/repo-c/.git',
  '{}','[]','{}','stage',1,'active',200,200),
 ('wf-stand-b','standalone-b',NULL,'orch-a','orchestrator','/repo-b','/repo-b','/repo-b/.git',
  '{}','[]','{}','stage',1,'active',250,250);
INSERT INTO orchestrators
 (id, token_hash, parent_session_id, initialized_at_ms, last_local_seq, cwd, physical_cwd, git_common_dir)
 VALUES ('orch-null', 'h-null', NULL, 1, 0, NULL, NULL, NULL);
INSERT INTO workflow_runs (
 id,workflow_id,session_id,orchestrator_id,initiator,cwd,physical_cwd,git_common_dir,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms
) VALUES
 ('wf-null-a','standalone-a',NULL,'orch-null','orchestrator','/repo-a','/repo-a','/repo-a/.git',
  '{}','[]','{}','stage',1,'exited',50,50),
 ('wf-null-b','standalone-b',NULL,'orch-null','orchestrator','/repo-b','/repo-b','/repo-b/.git',
  '{}','[]','{}','stage',1,'active',260,260);`
		_, execErr := tx.ExecContext(t.Context(), seed)
		return execErr
	}))

	repo := New(db)
	cutoff := time.UnixMilli(0)

	// Act & Assert /repo-a sees delegated runs wf-c and wf-b plus its own standalone wf-null-a,
	// while standalone runs in /repo-b (wf-stand-b, wf-null-b) do not leak into /repo-a.
	runsA, err := repo.ListOperatorRuns(t.Context(), operator.Scope{
		Root:         mo.Some("/repo-a"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	}, cutoff)
	require.NoError(t, err)
	require.Len(t, runsA, 3)
	require.Equal(t, "wf-c", runsA[0].RunID)
	require.Equal(t, "wf-b", runsA[1].RunID)
	require.Equal(t, "wf-null-a", runsA[2].RunID)

	// Act & Assert Initiator filter restricts strictly within the ancestor scope.
	runsByInitiator, err := repo.ListOperatorRuns(t.Context(), operator.Scope{
		Root:         mo.Some("/repo-a"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.Some("investigator"),
	}, cutoff)
	require.NoError(t, err)
	require.Len(t, runsByInitiator, 1)
	require.Equal(t, "wf-c", runsByInitiator[0].RunID)

	// Act & Assert /repo-c sees only wf-c and unrelated /repo-d sees none.
	runsC, err := repo.ListOperatorRuns(t.Context(), operator.Scope{
		Root:         mo.Some("/repo-c"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	}, cutoff)
	require.NoError(t, err)
	require.Len(t, runsC, 1)
	require.Equal(t, "wf-c", runsC[0].RunID)

	runsD, err := repo.ListOperatorRuns(t.Context(), operator.Scope{
		Root:         mo.Some("/repo-d"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	}, cutoff)
	require.NoError(t, err)
	require.Empty(t, runsD)
}

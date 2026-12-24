//go:build integration

package execution_test

import (
	"database/sql"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

type webSeed struct {
	id            string
	orchID        string
	localID       string
	agent         string
	initiator     string
	cwd           string
	physicalCWD   string
	gitCommonDir  mo.Option[string]
	description   string
	status        execution.Status
	lastEventSeq  int64
	createdAt     time.Time
	updatedAt     time.Time
	lastActivity  time.Time
	turnStartedAt mo.Option[time.Time]
	lastTurnAt    mo.Option[time.Time]
}

// TestWebMonitorProjectGroupingAndCycleSafety checks Git worktrees, non-Git dirs, nested children, and cycles.
func TestWebMonitorProjectGroupingAndCycleSafety(t *testing.T) {
	t.Parallel()
	// Arrange Git worktree + subdir, nested child in another dir, non-Git dir, and a corrupted parent cycle.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	gitDir := "/repos/alpha/.git"
	seedWebSession(t, writer, webSeed{
		id:            "sf-root-git",
		orchID:        "orch-1",
		localID:       "loc-root-git",
		agent:         "coder",
		initiator:     "orchestrator",
		cwd:           "/repos/alpha/pkg",
		physicalCWD:   "/repos/alpha/pkg",
		gitCommonDir:  mo.Some(gitDir),
		description:   "root git session",
		status:        execution.Running,
		lastEventSeq:  3,
		createdAt:     now.Add(-2 * time.Hour),
		updatedAt:     now.Add(-10 * time.Minute),
		lastActivity:  now.Add(-10 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-10 * time.Minute)),
	})
	// Secondary worktree of the same Git repo collapses to the same project_git_dir.
	seedWebSession(t, writer, webSeed{
		id:            "sf-worktree-git",
		orchID:        "orch-1",
		localID:       "loc-wt",
		agent:         "reviewer",
		initiator:     "orchestrator",
		cwd:           "/worktrees/alpha-wt",
		physicalCWD:   "/worktrees/alpha-wt",
		gitCommonDir:  mo.Some(gitDir),
		description:   "worktree session",
		status:        execution.Idle,
		lastEventSeq:  2,
		createdAt:     now.Add(-3 * time.Hour),
		updatedAt:     now.Add(-30 * time.Minute),
		lastActivity:  now.Add(-30 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-30 * time.Minute)),
	})
	// Nested child orchestrator whose parent is sf-root-git, running in a different non-Git CWD.
	seedOrchestrator(t, writer, "orch-child", mo.Some("sf-root-git"))
	seedWebSession(t, writer, webSeed{
		id:            "sf-nested-child",
		orchID:        "orch-child",
		localID:       "loc-child",
		agent:         "investigator",
		initiator:     "coder",
		cwd:           "/tmp/scratch",
		physicalCWD:   "/tmp/scratch",
		gitCommonDir:  mo.None[string](),
		description:   "nested child in scratch",
		status:        execution.Error,
		lastEventSeq:  1,
		createdAt:     now.Add(-1 * time.Hour),
		updatedAt:     now.Add(-5 * time.Minute),
		lastActivity:  now.Add(-5 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-5 * time.Minute)),
	})
	// Non-Git standalone project.
	seedWebSession(t, writer, webSeed{
		id:            "sf-nongit",
		orchID:        "orch-1",
		localID:       "loc-nongit",
		agent:         "coder",
		initiator:     "orchestrator",
		cwd:           "/srv/plain",
		physicalCWD:   "/srv/plain",
		gitCommonDir:  mo.None[string](),
		description:   "non-git project",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-4 * time.Hour),
		updatedAt:     now.Add(-1 * time.Hour),
		lastActivity:  now.Add(-1 * time.Hour),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-1 * time.Hour)),
	})
	// Corrupted 2-node parent cycle: sf-cyc-1 <-> sf-cyc-2.
	seedOrchestrator(t, writer, "orch-cyc-1", mo.None[string]())
	seedOrchestrator(t, writer, "orch-cyc-2", mo.None[string]())
	seedWebSession(t, writer, webSeed{
		id:            "sf-cyc-1",
		orchID:        "orch-cyc-1",
		localID:       "loc-cyc-1",
		agent:         "coder",
		initiator:     "orchestrator",
		cwd:           "/srv/cycle",
		physicalCWD:   "/srv/cycle",
		gitCommonDir:  mo.None[string](),
		description:   "cycle node 1",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-5 * time.Hour),
		updatedAt:     now.Add(-2 * time.Hour),
		lastActivity:  now.Add(-2 * time.Hour),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-2 * time.Hour)),
	})
	seedWebSession(t, writer, webSeed{
		id:            "sf-cyc-2",
		orchID:        "orch-cyc-2",
		localID:       "loc-cyc-2",
		agent:         "coder",
		initiator:     "coder",
		cwd:           "/srv/cycle",
		physicalCWD:   "/srv/cycle",
		gitCommonDir:  mo.None[string](),
		description:   "cycle node 2",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-5 * time.Hour),
		updatedAt:     now.Add(-2 * time.Hour),
		lastActivity:  now.Add(-2 * time.Hour),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-2 * time.Hour)),
	})
	_, err := writer.ExecContext(
		t.Context(),
		`UPDATE orchestrators SET parent_session_id='sf-cyc-2' WHERE id='orch-cyc-1'`,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		t.Context(),
		`UPDATE orchestrators SET parent_session_id='sf-cyc-1' WHERE id='orch-cyc-2'`,
	)
	require.NoError(t, err)

	// Act by reading the sessions with canonical project metadata.
	for _, tc := range []struct {
		id, git, dir string
	}{
		{id: "sf-root-git", git: gitDir, dir: ""},
		{id: "sf-worktree-git", git: gitDir, dir: ""},
		{id: "sf-nested-child", git: gitDir, dir: ""},
		{id: "sf-nongit", git: "", dir: "/srv/plain"},
		{id: "sf-cyc-1", git: "", dir: "/srv/cycle"},
		{id: "sf-cyc-2", git: "", dir: "/srv/cycle"},
	} {
		record, found, readErr := repo.GetWebSession(t.Context(), tc.id)

		// Assert each read resolves the expected root identity, even with a cycle.
		require.NoError(t, readErr)
		require.True(t, found)
		require.Equal(t, tc.git, record.ProjectGitDir, tc.id)
		require.Equal(t, tc.dir, record.ProjectDir, tc.id)
	}
}

// TestWebMonitorSessionAndEventReads checks historical session metadata and bounded event pages.
func TestWebMonitorSessionAndEventReads(t *testing.T) {
	t.Parallel()
	// Arrange a historical session with persisted timestamps and committed events.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	stamp := now.Add(-72 * time.Hour)
	const dir = "/srv/history"
	seedOrchestrator(t, writer, "orch-hist-01", mo.None[string]())
	seedWebSession(t, writer, webSeed{
		id:            "sf-hist-01",
		orchID:        "orch-hist-01",
		localID:       "loc-01",
		agent:         "reviewer",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "historical session",
		status:        execution.Idle,
		lastEventSeq:  3,
		createdAt:     stamp.Add(-time.Minute),
		updatedAt:     stamp,
		lastActivity:  stamp,
		turnStartedAt: mo.Some(stamp.Add(-30 * time.Second)),
		lastTurnAt:    mo.Some(stamp),
	})
	for seq := int64(1); seq <= 3; seq++ {
		_, err := writer.ExecContext(
			t.Context(),
			`INSERT INTO session_events(session_id,seq,prompt_number,kind,payload_json,created_at_ms)
 VALUES('sf-hist-01',?,1,'session_created','{}',?)`,
			seq,
			now.Add(time.Duration(seq)*time.Second).UnixMilli(),
		)
		require.NoError(t, err)
	}

	_, err := writer.ExecContext(t.Context(), `INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 SELECT o.task_id,o.owner_id,e.session_id,e.seq FROM session_events e JOIN sessions s ON s.id=e.session_id
 JOIN task_owners o ON o.owner_id=s.orchestrator_id`)
	require.NoError(t, err)

	// Act by reading existing and missing sessions and a bounded window of events.
	rec, found, err := repo.GetWebSession(t.Context(), "sf-hist-01")
	require.NoError(t, err)
	_, missingFound, err := repo.GetWebSession(t.Context(), "sf-missing")
	require.NoError(t, err)

	events, err := repo.ReadWebEventPage(t.Context(), webmonitor.WebEventQuery{
		ID:    "sf-hist-01",
		After: 1,
		Upper: 3,
		Limit: 10,
	})
	require.NoError(t, err)

	// Assert historical session metadata remains available and event bounds are respected.
	require.True(t, found)
	require.True(t, rec.TurnStartedAt.IsSome())
	require.False(t, missingFound)

	require.Len(t, events, 2)
	require.Equal(t, int64(2), events[0].Seq)
	require.Equal(t, int64(3), events[1].Seq)
}

func seedOrchestrator(t *testing.T, writer *sql.DB, id string, parentSessionID mo.Option[string]) {
	t.Helper()
	_, err := writer.ExecContext(
		t.Context(),
		`INSERT INTO orchestrators(id, token_hash, parent_session_id, initialized_at_ms, last_local_seq)
 VALUES(?, ?, ?, 1, 0)`,
		id,
		"hash-"+id,
		parentSessionID.ToPointer(),
	)
	require.NoError(t, err)
}

func seedWebSession(t *testing.T, writer *sql.DB, s webSeed) {
	t.Helper()
	const insert = `INSERT INTO sessions(
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,git_common_dir,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 turn_started_at_ms,last_turn_at_ms,launch_settings_json,driver_launch_json)
 VALUES(?,?,?,?, 'local','pi_rpc', ?,?,?,?,?, ?,1,?,'h','1', ?,?,?,?,?, '{}','{}')`
	var turnStarted *int64
	if ts, ok := s.turnStartedAt.Get(); ok {
		turnStarted = new(ts.UnixMilli())
	}
	var lastTurn *int64
	if ts, ok := s.lastTurnAt.Get(); ok {
		lastTurn = new(ts.UnixMilli())
	}
	_, err := writer.ExecContext(
		t.Context(),
		insert,
		s.id, s.orchID, s.localID, s.agent,
		s.initiator, s.cwd, s.physicalCWD, s.gitCommonDir.ToPointer(), s.description,
		s.status, s.lastEventSeq,
		s.createdAt.UnixMilli(), s.updatedAt.UnixMilli(), s.lastActivity.UnixMilli(),
		turnStarted, lastTurn,
	)
	require.NoError(t, err)
}

//go:build integration

package execution_test

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/inspection"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// TestOperatorChainVisibilityDirectAndNested verifies direct and multi-hop cross-repo visibility without duplicates.
func TestOperatorChainVisibilityDirectAndNested(t *testing.T) {
	t.Parallel()

	// Arrange root orchestrator in /repo-a spawning sf-1 in /repo-b, which spawns sf-2 in /repo-c.
	repo, writer := openEmptyOperatorRepo(t)
	now := time.UnixMilli(100_000).UTC()
	seedOrchestratorRow(t, writer, "orch-a", "hash-a", mo.None[string](), mo.Some("/repo-a"), mo.Some("/repo-a/.git"))
	seedChainSession(
		t,
		writer,
		"sf-1",
		"orch-a",
		"orchestrator",
		"/repo-b",
		mo.Some("/repo-b/.git"),
		execution.Running,
		now,
	)
	seedOrchestratorRow(t, writer, "orch-b", "hash-b", mo.Some("sf-1"), mo.None[string](), mo.None[string]())
	seedChainSession(
		t,
		writer,
		"sf-2",
		"orch-b",
		"investigator",
		"/repo-c",
		mo.Some("/repo-c/.git"),
		execution.Running,
		now.Add(time.Second),
	)

	// Act & Assert repo-a sees both sf-1 and sf-2 once by Root and by GitCommonDir, with readable history boundaries.
	repoAByRoot, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-a"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"sf-2", "sf-1"}, sessionIDs(repoAByRoot))

	repoAByGit, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.None[string](),
			GitCommonDir: mo.Some("/repo-a/.git"),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"sf-2", "sf-1"}, sessionIDs(repoAByGit))

	boundaryA, err := repo.FindHistoryBoundary(t.Context(), "sf-2", operator.Scope{
		Root:         mo.Some("/repo-a"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	})
	require.NoError(t, err)
	require.Equal(t, mo.Some[int64](3), boundaryA)

	// Act & Assert repo-b sees sf-1 and sf-2, repo-c sees only sf-2, and unrelated repo-d sees none.
	repoB, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-b"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"sf-2", "sf-1"}, sessionIDs(repoB))

	repoC, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-c"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"sf-2"}, sessionIDs(repoC))

	repoD, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-d"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Empty(t, repoD)

	boundaryD, err := repo.FindHistoryBoundary(t.Context(), "sf-2", operator.Scope{
		Root:         mo.Some("/repo-d"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	})
	require.NoError(t, err)
	require.True(t, boundaryD.IsNone())
}

// TestOperatorChainVisibilityNullOriginFallback verifies legacy NULL-origin root orchestrators fall back
// only to their workflow_runs and never to sibling sessions or when explicit origin is recorded.
func TestOperatorChainVisibilityNullOriginFallback(t *testing.T) {
	t.Parallel()

	// Arrange three root orchestrators:
	// 1. orch-wf (NULL origin) with a workflow_run in /repo-a and child sf-wf in /repo-b.
	// 2. orch-sib (NULL origin) with a sibling session in /repo-a (no workflow_run) and child sf-sib in /repo-b.
	// 3. orch-explicit (explicit origin /repo-x) with a workflow_run in /repo-a and child sf-exp in /repo-b.
	repo, writer := openEmptyOperatorRepo(t)
	now := time.UnixMilli(200_000).UTC()

	seedOrchestratorRow(t, writer, "orch-wf", "hash-wf", mo.None[string](), mo.None[string](), mo.None[string]())
	seedStandaloneWorkflowRun(t, writer, "wf-a", "orch-wf", "/repo-a", mo.Some("/repo-a/.git"))
	seedChainSession(
		t,
		writer,
		"sf-wf",
		"orch-wf",
		"orchestrator",
		"/repo-b",
		mo.None[string](),
		execution.Running,
		now,
	)

	seedOrchestratorRow(t, writer, "orch-sib", "hash-sib", mo.None[string](), mo.None[string](), mo.None[string]())
	seedChainSession(
		t,
		writer,
		"sf-sib-a",
		"orch-sib",
		"orchestrator",
		"/repo-a",
		mo.None[string](),
		execution.Idle,
		now,
	)
	seedChainSession(
		t,
		writer,
		"sf-sib-b",
		"orch-sib",
		"orchestrator",
		"/repo-b",
		mo.None[string](),
		execution.Running,
		now.Add(time.Second),
	)

	seedOrchestratorRow(t, writer, "orch-exp", "hash-exp", mo.None[string](), mo.Some("/repo-x"), mo.None[string]())
	seedStandaloneWorkflowRun(t, writer, "wf-exp-a", "orch-exp", "/repo-a", mo.None[string]())
	seedChainSession(
		t,
		writer,
		"sf-exp",
		"orch-exp",
		"orchestrator",
		"/repo-b",
		mo.None[string](),
		execution.Running,
		now.Add(2*time.Second),
	)

	// Act by querying /repo-a.
	got, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-a"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})

	// Assert sf-wf (via workflow_runs fallback) and sf-sib-a (direct match) appear, while sf-sib-b and sf-exp do not.
	require.NoError(t, err)
	require.Equal(t, []string{"sf-sib-a", "sf-wf"}, sessionIDs(got))
}

// TestOperatorChainVisibilityInitiatorAndInactiveCap verifies strict initiator filtering and active-first capping.
func TestOperatorChainVisibilityInitiatorAndInactiveCap(t *testing.T) {
	t.Parallel()

	// Arrange a chain with mixed initiators plus 25 inactive local sessions and one running cross-repo descendant.
	repo, writer := openEmptyOperatorRepo(t)
	now := time.UnixMilli(500_000).UTC()
	seedOrchestratorRow(t, writer, "orch-a", "hash-a", mo.None[string](), mo.Some("/repo-a"), mo.None[string]())
	seedChainSession(t, writer, "sf-1", "orch-a", "orchestrator", "/repo-b", mo.None[string](), execution.Running, now)
	seedOrchestratorRow(t, writer, "orch-b", "hash-b", mo.Some("sf-1"), mo.None[string](), mo.None[string]())
	seedChainSession(
		t,
		writer,
		"sf-2",
		"orch-b",
		"investigator",
		"/repo-c",
		mo.None[string](),
		execution.Running,
		now.Add(time.Second),
	)
	for i := range 25 {
		seedChainSession(
			t,
			writer,
			fmt.Sprintf("sf-local-%02d", i),
			"orch-a",
			"orchestrator",
			"/repo-a",
			mo.None[string](),
			execution.Idle,
			now.Add(time.Duration(i+2)*time.Second),
		)
	}

	// Act with Initiator=investigator.
	byInitiator, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-a"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.Some("investigator"),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})

	// Assert only sf-2 is returned; sf-1 (initiator=orchestrator) is excluded.
	require.NoError(t, err)
	require.Equal(t, []string{"sf-2"}, sessionIDs(byInitiator))

	// Act with InactiveLimit=20 and InactiveSince covering all local inactive sessions.
	capped, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-a"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: now,
		InactiveLimit: 20,
		Faults:        nil,
	})

	// Assert both running cross-repo descendants appear first and total count is 2 active + 20 inactive.
	require.NoError(t, err)
	require.Len(t, capped, 22)
	require.Equal(t, []string{"sf-2", "sf-1"}, sessionIDs(capped[:2]))
}

// TestOperatorChainVisibilityCycleSafety verifies corrupted parent_session_id cycles terminate boundedly.
func TestOperatorChainVisibilityCycleSafety(t *testing.T) {
	t.Parallel()

	// Arrange a corrupted cycle: orch-1 -> sf-1 -> orch-2 -> sf-2 -> orch-1.
	repo, writer := openEmptyOperatorRepo(t)
	now := time.UnixMilli(300_000).UTC()
	seedOrchestratorRow(t, writer, "orch-1", "hash-1", mo.None[string](), mo.Some("/repo-a"), mo.None[string]())
	seedChainSession(t, writer, "sf-1", "orch-1", "orchestrator", "/repo-b", mo.None[string](), execution.Running, now)
	seedOrchestratorRow(t, writer, "orch-2", "hash-2", mo.Some("sf-1"), mo.None[string](), mo.None[string]())
	seedChainSession(
		t,
		writer,
		"sf-2",
		"orch-2",
		"orchestrator",
		"/repo-c",
		mo.None[string](),
		execution.Running,
		now.Add(time.Second),
	)
	_, err := writer.ExecContext(t.Context(), `UPDATE orchestrators SET parent_session_id='sf-2' WHERE id='orch-1'`)
	require.NoError(t, err)

	// Act by querying ListOperatorSessions against the cyclic data.
	got, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/repo-a"),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	// Assert ListOperatorSessions terminates and returns both sessions.
	require.NoError(t, err)
	require.Equal(t, []string{"sf-2", "sf-1"}, sessionIDs(got))

	// Act by querying FindHistoryBoundary against the cyclic data.
	boundary, err := repo.FindHistoryBoundary(t.Context(), "sf-2", operator.Scope{
		Root:         mo.Some("/repo-a"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	})
	// Assert FindHistoryBoundary terminates and returns the expected sequence.
	require.NoError(t, err)
	require.Equal(t, mo.Some[int64](3), boundary)
}

// openEmptyOperatorRepo opens inspection and fixture-write handles on the same empty, migrated store.
func openEmptyOperatorRepo(t *testing.T) (*inspection.Service, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	db := store.OpenSeededTestDB(t, dir)
	return inspection.New(db.Reader), openMigrationDB(t, dir)
}

func seedOrchestratorRow(
	t *testing.T,
	writer *sql.DB,
	id, tokenHash string,
	parentSessionID, physicalCWD, gitCommonDir mo.Option[string],
) {
	t.Helper()
	_, err := writer.ExecContext(
		t.Context(),
		`INSERT INTO orchestrators
 (id, token_hash, parent_session_id, initialized_at_ms, last_local_seq, cwd, physical_cwd, git_common_dir)
 VALUES (?, ?, ?, 1, 0, ?, ?, ?)`,
		id,
		tokenHash,
		parentSessionID.ToPointer(),
		physicalCWD.ToPointer(),
		physicalCWD.ToPointer(),
		gitCommonDir.ToPointer(),
	)
	require.NoError(t, err)
}

func seedChainSession(
	t *testing.T,
	writer *sql.DB,
	id, orchestratorID, initiator, directory string,
	gitCommonDir mo.Option[string],
	status execution.Status,
	last time.Time,
) {
	t.Helper()
	_, err := writer.ExecContext(
		t.Context(),
		`INSERT INTO sessions (
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,git_common_dir,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,last_turn_at_ms,launch_settings_json,driver_launch_json
 ) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,NULL,1,3,'h','1.0',?,?,?,?,?,?)`,
		id,
		orchestratorID,
		id,
		"analyst",
		"pi",
		"pi-rpc",
		initiator,
		directory,
		directory,
		gitCommonDir.ToPointer(),
		"chain task",
		string(status),
		last.UnixMilli(),
		last.UnixMilli(),
		last.UnixMilli(),
		last.UnixMilli(),
		"{}",
		"{}",
	)
	require.NoError(t, err)
}

func seedStandaloneWorkflowRun(
	t *testing.T,
	writer *sql.DB,
	runID, orchestratorID, physicalCWD string,
	gitCommonDir mo.Option[string],
) {
	t.Helper()
	_, err := writer.ExecContext(
		t.Context(),
		`INSERT INTO workflow_runs (
 id,workflow_id,session_id,orchestrator_id,initiator,cwd,physical_cwd,git_common_dir,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms
 ) VALUES (?,?,NULL,?,'orchestrator',?,?,?,'{}','[]','{}','stage',1,'active',1,1)`,
		runID,
		"coding",
		orchestratorID,
		physicalCWD,
		physicalCWD,
		gitCommonDir.ToPointer(),
	)
	require.NoError(t, err)
}

func sessionIDs(records []operator.SessionRecord) []string {
	ids := make([]string, len(records))
	for i := range records {
		ids[i] = records[i].View.ID
	}
	return ids
}

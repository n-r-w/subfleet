//go:build integration

package execution_test

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/inspection"

	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// TestOperatorListWindowsOnlyVisibleInactiveSessions checks both scope predicates before limiting inactive rows.
func TestOperatorListWindowsOnlyVisibleInactiveSessions(t *testing.T) {
	t.Parallel()
	// Arrange visible inactive rows, older active rows, and newer rows from unrelated worktrees and initiators.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 25; i++ {
		last := now.Add(-time.Duration(i) * time.Minute)
		seedOperatorSession(
			t,
			writer,
			fmt.Sprintf("visible-%02d", i),
			"selected",
			"/project/nested",
			execution.Suspended,
			last,
		)
		seedOperatorSession(
			t,
			writer,
			fmt.Sprintf("outside-%02d", i),
			"selected",
			"/project-elsewhere",
			execution.Idle,
			now,
		)
		seedOperatorSession(t, writer, fmt.Sprintf("hidden-%02d", i), "other", "/project", execution.Idle, now)
	}
	seedOperatorSession(t, writer, "starting", "selected", "/project", execution.Starting, now.Add(-48*time.Hour))
	seedOperatorSession(t, writer, "running", "selected", "/project/nested", execution.Running, now.Add(-48*time.Hour))
	seedOperatorSession(t, writer, "too-old", "selected", "/project", execution.Error, now.Add(-48*time.Hour))

	// Act by querying the project window, an unrestricted archive and history by an explicit global ID.
	scope := operator.Scope{
		Root:         mo.Some("/project"),
		Initiator:    mo.Some("selected"),
		GitCommonDir: mo.None[string](),
	}
	list, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope:         scope,
		InactiveSince: now.Add(-24 * time.Hour),
		InactiveLimit: 20,
		Faults:        nil,
	})
	require.NoError(t, err)
	all, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{})
	require.NoError(t, err)
	rootList, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/"),
			Initiator:    mo.None[string](),
			GitCommonDir: mo.None[string](),
		},
		InactiveSince: now.Add(-24 * time.Hour),
		InactiveLimit: 100,
		Faults:        nil,
	})
	require.NoError(t, err)
	old, err := repo.FindHistoryBoundary(t.Context(), "too-old", scope)
	require.NoError(t, err)
	hidden, err := repo.FindHistoryBoundary(t.Context(), "hidden-01", scope)
	require.NoError(t, err)

	// Assert no hidden or old rows occupy a slot, ordering is repeatable and the window does not hide explicit history.
	require.Len(t, list, 22)
	require.Equal(t, "running", list[0].View.ID)
	require.Equal(t, "starting", list[1].View.ID)
	for i, row := range list[2:] {
		require.Equal(t, fmt.Sprintf("visible-%02d", i+1), row.View.ID)
	}
	require.Len(t, all, 78)
	require.Len(t, rootList, 77)
	require.Equal(t, mo.Some(int64(0)), old)
	require.True(t, hidden.IsNone())
}

// TestOperatorListOrdersAndWindowsNullLastTurnByUpdatedAt verifies that sessions with NULL last_turn_at_ms
// fall back to updated_at_ms for ordering and inactive windowing.
func TestOperatorListOrdersAndWindowsNullLastTurnByUpdatedAt(t *testing.T) {
	t.Parallel()
	// Arrange settled sessions alongside SubmissionFailed-style sessions whose last_turn_at_ms is NULL.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	seedOperatorSession(t, writer, "settled-newest", "selected", "/project", execution.Idle, now.Add(-5*time.Minute))
	seedOperatorSessionNullLastTurn(
		t,
		writer,
		"null-recent",
		"selected",
		"/project",
		execution.Error,
		now.Add(-10*time.Minute),
	)
	seedOperatorSession(t, writer, "settled-older", "selected", "/project", execution.Idle, now.Add(-20*time.Minute))
	seedOperatorSessionNullLastTurn(
		t,
		writer,
		"null-old",
		"selected",
		"/project",
		execution.Error,
		now.Add(-48*time.Hour),
	)

	// Act by querying both the unfiltered Operator listing and the workspace-scoped 24-hour inactive window.
	all, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{})
	require.NoError(t, err)
	windowed, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Root:         mo.Some("/project"),
			Initiator:    mo.Some("selected"),
			GitCommonDir: mo.None[string](),
		},
		InactiveSince: now.Add(-24 * time.Hour),
		InactiveLimit: 20,
		Faults:        nil,
	})
	require.NoError(t, err)

	// Assert NULL last_turn_at_ms rows sort by updated_at_ms in both queries and respect the inactive window.
	require.Len(t, all, 4)
	require.Equal(t, "settled-newest", all[0].View.ID)
	require.Equal(t, "null-recent", all[1].View.ID)
	require.Equal(t, "settled-older", all[2].View.ID)
	require.Equal(t, "null-old", all[3].View.ID)

	require.Len(t, windowed, 3)
	require.Equal(t, "settled-newest", windowed[0].View.ID)
	require.Equal(t, "null-recent", windowed[1].View.ID)
	require.Equal(t, "settled-older", windowed[2].View.ID)
}

// TestOperatorListAndHistoryFilterByGitCommonDir checks Git repository and initiator filtering before inactive limits.
func TestOperatorListAndHistoryFilterByGitCommonDir(t *testing.T) {
	t.Parallel()
	// Arrange sessions in the target repo across worktrees, another repo, non-Git directories, and another initiator.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	const targetRepo, otherRepo = "/repos/target/.git", "/repos/other/.git"
	for i := 1; i <= 25; i++ {
		last := now.Add(-time.Duration(i) * time.Minute)
		seedOperatorSessionWithGit(
			t, writer, fmt.Sprintf("repo-%02d", i), "selected", "/worktrees/a",
			mo.Some(targetRepo), execution.Suspended, last,
		)
		seedOperatorSessionWithGit(
			t, writer, fmt.Sprintf("other-repo-%02d", i), "selected", "/repos/other",
			mo.Some(otherRepo), execution.Idle, now,
		)
		seedOperatorSessionWithGit(
			t, writer, fmt.Sprintf("non-git-%02d", i), "selected", "/worktrees/a",
			mo.None[string](), execution.Idle, now,
		)
		seedOperatorSessionWithGit(
			t, writer, fmt.Sprintf("other-initiator-%02d", i), "other", "/worktrees/b",
			mo.Some(targetRepo), execution.Idle, now,
		)
	}
	seedOperatorSessionWithGit(
		t, writer, "active-worktree", "selected", "/worktrees/b",
		mo.Some(targetRepo), execution.Running, now.Add(-48*time.Hour),
	)
	seedOperatorSessionWithGit(
		t, writer, "old-repo", "selected", "/worktrees/b",
		mo.Some(targetRepo), execution.Error, now.Add(-48*time.Hour),
	)

	// Act by querying the repository scope with a 24-hour window and checking history boundaries.
	scope := operator.Scope{
		Root:         mo.None[string](),
		GitCommonDir: mo.Some(targetRepo),
		Initiator:    mo.Some("selected"),
	}
	list, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope:         scope,
		InactiveSince: now.Add(-24 * time.Hour),
		InactiveLimit: 20,
		Faults:        nil,
	})
	require.NoError(t, err)
	oldBoundary, err := repo.FindHistoryBoundary(t.Context(), "old-repo", scope)
	require.NoError(t, err)
	otherRepoBoundary, err := repo.FindHistoryBoundary(t.Context(), "other-repo-01", scope)
	require.NoError(t, err)
	nonGitBoundary, err := repo.FindHistoryBoundary(t.Context(), "non-git-01", scope)
	require.NoError(t, err)
	otherInitiatorBoundary, err := repo.FindHistoryBoundary(t.Context(), "other-initiator-01", scope)
	require.NoError(t, err)

	// Assert only target-repo sessions for the initiator fill the window, and history enforces the same filter.
	require.Len(t, list, 21)
	require.Equal(t, "active-worktree", list[0].View.ID)
	for i, row := range list[1:] {
		require.Equal(t, fmt.Sprintf("repo-%02d", i+1), row.View.ID)
	}
	require.Equal(t, mo.Some(int64(0)), oldBoundary)
	require.True(t, otherRepoBoundary.IsNone())
	require.True(t, nonGitBoundary.IsNone())
	require.True(t, otherInitiatorBoundary.IsNone())
}

// TestOperatorEventPagesReleaseWALReaders verifies cursor order and transaction release before network use.
func TestOperatorEventPagesReleaseWALReaders(t *testing.T) {
	t.Parallel()
	// Arrange one journal with a known upper bound followed by a later committed event.
	repo, writer := openOperatorRepo(t)
	seedOperatorSession(t, writer, "sf-1", "selected", "/project", execution.Running, time.UnixMilli(1))
	const events = `UPDATE sessions SET driver='tmux_session' WHERE id='sf-1';
 INSERT INTO session_events VALUES ('sf-1',1,1,'session_created','{}',1),
 ('sf-1',2,1,'output','{"text":"hello","kind":"tool_result","tool_id":"call-2","is_error":false}',2),
 ('sf-1',3,1,'turn_finished','{"response":"","pane_screen":"saved screen","failure":
 {"code":"original","message":"outer: inner!\nsecond line.","uncertain":false}}',3),
 ('sf-1',4,1,'output','{"kind":"tool_call","tool":"read_file","tool_args":{}}',4),
 ('sf-1',5,1,'checkpoint_saved','{}',5);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 SELECT 'orch-1','orch-1',session_id,seq FROM session_events`
	_, err := writer.ExecContext(t.Context(), events)
	require.NoError(t, err)

	// Act by fetching one page and using the writer while the initiator still retains that page.
	first, err := repo.ReadEventPage(t.Context(), operator.EventQuery{
		ID:    "sf-1",
		After: 0,
		Upper: 3,
		Limit: 2,
	})
	require.NoError(t, err)
	var busy, frames, checkpointed int
	require.NoError(t, writer.QueryRowContext(t.Context(), `PRAGMA wal_checkpoint(TRUNCATE)`).
		Scan(&busy, &frames, &checkpointed))
	next, err := repo.ReadEventPage(
		t.Context(),
		operator.EventQuery{
			ID:    "sf-1",
			After: first[1].Seq,
			Upper: 3,
			Limit: 2,
		},
	)
	require.NoError(t, err)

	current, err := repo.ReadEventPage(t.Context(), operator.EventQuery{
		ID:    "sf-1",
		After: 3,
		Upper: 5,
		Limit: 2,
	})
	require.NoError(t, err)

	// Assert the retained page did not pin the WAL and the final page did not include a newer event.
	require.Zero(t, busy)
	require.Len(t, first, 2)
	require.EqualValues(t, 1, first[0].Seq)
	require.EqualValues(t, 2, first[1].Seq)
	require.Equal(t, execution.HistoryFacts{}, first[0].Facts)
	require.Equal(t, mo.Some("hello"), first[1].Facts.Text)
	require.Equal(t, mo.Some(execution.ToolResult), first[1].Facts.OutputKind)
	require.Equal(t, mo.Some("call-2"), first[1].Facts.ToolCallID)
	require.Equal(t, mo.Some(false), first[1].Facts.Failed)
	require.True(t, first[1].Facts.Response.IsAbsent())
	require.True(t, first[1].Facts.ToolSubject.IsAbsent())
	require.Nil(t, first[1].Facts.ToolArgs)
	require.Len(t, next, 1)
	require.EqualValues(t, 3, next[0].Seq)
	require.Equal(t, mo.Some(""), next[0].Facts.Response)
	require.Equal(t, mo.Some("saved screen"), next[0].Facts.PaneScreen)
	require.True(t, next[0].Facts.Failed.IsAbsent())
	require.Equal(t, mo.Some(execution.HistoryFailure{
		Code:           "original",
		Message:        "outer: inner!\nsecond line.",
		Uncertain:      false,
		MayHaveEffects: mo.None[bool](),
	}), next[0].Facts.Failure)

	// Assert an explicit empty argument object is distinct from the old result without arguments.
	require.Len(t, current, 2)
	require.Equal(t, map[string]any{}, current[0].Facts.ToolArgs)
	require.Equal(t, execution.CheckpointSaved, current[1].Kind)
}

// openOperatorRepo opens a private migrated repository for operator query tests.
func openOperatorRepo(t *testing.T) (*inspection.Service, *sql.DB) {
	t.Helper()
	db, writer := openStores(t)
	return inspection.New(db.Reader), writer
}

// openStores opens migrated state and a fixture writer with the initial orchestrator row installed.
func openStores(t *testing.T) (*sqlite.Service, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	db := store.OpenSeededTestDB(t, dir)
	writer := openMigrationDB(t, dir)
	_, err := writer.ExecContext(
		t.Context(),
		`INSERT INTO orchestrators (id, token_hash, parent_session_id, initialized_at_ms, last_local_seq)
 VALUES ('orch-1','verifier',NULL,1,0)`,
	)
	require.NoError(t, err)
	return db, writer
}

// seedOperatorSession inserts a session with controlled path, initiator and turn time.
func seedOperatorSession(
	t *testing.T,
	writer *sql.DB,
	id, initiator, directory string,
	status execution.Status,
	last time.Time,
) {
	t.Helper()
	seedOperatorSessionWithGit(t, writer, id, initiator, directory, mo.None[string](), status, last)
}

// seedOperatorSessionWithGit inserts a session with controlled path, Git common directory, initiator and turn time.
func seedOperatorSessionWithGit(
	t *testing.T,
	writer *sql.DB,
	id, initiator, directory string,
	gitCommonDir mo.Option[string],
	status execution.Status,
	last time.Time,
) {
	t.Helper()
	const insert = `INSERT INTO sessions(
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,git_common_dir,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 last_turn_at_ms,launch_settings_json,driver_launch_json)
 VALUES(?,'orch-1',?,'reviewer','local','pi_rpc',?, '/authored',?,?,'',?,1,0,'h','1',1,?,?,?,'{}','{}')`
	ms := last.UnixMilli()
	_, err := writer.ExecContext(
		t.Context(), insert, id, id, initiator, directory, gitCommonDir.ToPointer(), status, ms, ms, ms,
	)
	require.NoError(t, err)
}

// seedOperatorSessionNullLastTurn inserts a session whose last_turn_at_ms is NULL and updated_at_ms is controlled.
func seedOperatorSessionNullLastTurn(
	t *testing.T,
	writer *sql.DB,
	id, initiator, directory string,
	status execution.Status,
	updatedAt time.Time,
) {
	t.Helper()
	const insert = `INSERT INTO sessions(
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,git_common_dir,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 last_turn_at_ms,launch_settings_json,driver_launch_json)
 VALUES(?,'orch-1',?,'reviewer','local','pi_rpc',?,'/authored',?,NULL,'',?,0,0,'h','1',1,?,?,NULL,'{}','{}')`
	ms := updatedAt.UnixMilli()
	_, err := writer.ExecContext(
		t.Context(), insert, id, id, initiator, directory, status, ms, ms,
	)
	require.NoError(t, err)
}

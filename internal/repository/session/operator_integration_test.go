//go:build integration

package session

import (
	"fmt"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// TestOperatorListWindowsOnlyVisibleInactiveSessions checks both scope predicates before limiting inactive rows.
func TestOperatorListWindowsOnlyVisibleInactiveSessions(t *testing.T) {
	t.Parallel()
	// Arrange visible inactive rows, older active rows, and newer rows from unrelated worktrees and callers.
	repo := openOperatorRepo(t)
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 25; i++ {
		last := now.Add(-time.Duration(i) * time.Minute)
		seedOperatorSession(
			t,
			repo,
			fmt.Sprintf("visible-%02d", i),
			"selected",
			"/project/nested",
			state.Suspended,
			last,
		)
		seedOperatorSession(t, repo, fmt.Sprintf("outside-%02d", i), "selected", "/project-elsewhere", state.Idle, now)
		seedOperatorSession(t, repo, fmt.Sprintf("hidden-%02d", i), "other", "/project", state.Idle, now)
	}
	seedOperatorSession(t, repo, "second-root", "selected", "/second", state.Idle, now)
	seedOperatorSession(t, repo, "starting", "selected", "/project", state.Starting, now.Add(-48*time.Hour))
	seedOperatorSession(t, repo, "running", "selected", "/project/nested", state.Running, now.Add(-48*time.Hour))
	seedOperatorSession(t, repo, "too-old", "selected", "/project", state.Error, now.Add(-48*time.Hour))

	// Act by querying the project window, an unrestricted archive and history by an explicit global ID.
	scope := operator.Scope{
		Roots:        []string{"/project", "/second"},
		Caller:       mo.Some("selected"),
		GitCommonDir: mo.None[string](),
	}
	list, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope:         scope,
		InactiveSince: now.Add(-24 * time.Hour),
		InactiveLimit: 20,
	})
	require.NoError(t, err)
	all, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{})
	require.NoError(t, err)
	rootList, err := repo.ListOperatorSessions(t.Context(), operator.ListQuery{
		Scope: operator.Scope{
			Roots:        []string{"/"},
			Caller:       mo.None[string](),
			GitCommonDir: mo.None[string](),
		},
		InactiveSince: now.Add(-24 * time.Hour),
		InactiveLimit: 100,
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
	require.Equal(t, "second-root", list[2].View.ID)
	for i, row := range list[3:] {
		require.Equal(t, fmt.Sprintf("visible-%02d", i+1), row.View.ID)
	}
	require.Len(t, all, 79)
	require.Len(t, rootList, 78)
	require.Equal(t, mo.Some(int64(0)), old)
	require.True(t, hidden.IsNone())
}

// TestOperatorEventPagesReleaseWALReaders verifies cursor order and transaction release before network use.
func TestOperatorEventPagesReleaseWALReaders(t *testing.T) {
	t.Parallel()
	// Arrange one journal with a known upper bound followed by a later committed event.
	repo := openOperatorRepo(t)
	seedOperatorSession(t, repo, "sf-1", "selected", "/project", state.Running, time.UnixMilli(1))
	const events = `INSERT INTO session_events VALUES ('sf-1',1,1,'session_created','{}',1),
 ('sf-1',2,1,'output','{"text":"hello","kind":"tool_result","tool_id":"call-2","is_error":false}',2),
 ('sf-1',3,1,'turn_finished','{"response":"","failure":
 {"code":"original","message":"outer: inner!\nsecond line.","uncertain":false}}',3),
 ('sf-1',4,1,'output','{"kind":"tool_call","tool":"read_file","tool_args":{}}',4)`
	_, err := repo.writer.ExecContext(t.Context(), events)
	require.NoError(t, err)

	// Act by fetching one page and using the writer while the caller still retains that page.
	first, err := repo.ReadEventPage(t.Context(), operator.EventQuery{
		ID:    "sf-1",
		After: 0,
		Upper: 3,
		Limit: 2,
	})
	require.NoError(t, err)
	var busy, frames, checkpointed int
	require.NoError(t, repo.writer.QueryRowContext(t.Context(), `PRAGMA wal_checkpoint(TRUNCATE)`).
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
		Upper: 4,
		Limit: 1,
	})
	require.NoError(t, err)

	// Assert the retained page did not pin the WAL and the final page did not include a newer event.
	require.Zero(t, busy)
	require.Len(t, first, 2)
	require.EqualValues(t, 1, first[0].Seq)
	require.EqualValues(t, 2, first[1].Seq)
	require.Equal(t, state.HistoryFacts{}, first[0].Facts)
	require.Equal(t, mo.Some("hello"), first[1].Facts.Text)
	require.Equal(t, mo.Some(state.ToolResult), first[1].Facts.OutputKind)
	require.Equal(t, mo.Some("call-2"), first[1].Facts.ToolCallID)
	require.Equal(t, mo.Some(false), first[1].Facts.Failed)
	require.True(t, first[1].Facts.Response.IsAbsent())
	require.True(t, first[1].Facts.ToolSubject.IsAbsent())
	require.Nil(t, first[1].Facts.ToolArgs)
	require.Len(t, next, 1)
	require.EqualValues(t, 3, next[0].Seq)
	require.Equal(t, mo.Some(""), next[0].Facts.Response)
	require.True(t, next[0].Facts.Failed.IsAbsent())
	require.Equal(t, mo.Some(state.HistoryFailure{
		Code:           "original",
		Message:        "outer: inner!\nsecond line.",
		Uncertain:      false,
		MayHaveEffects: mo.None[bool](),
	}), next[0].Facts.Failure)

	// Assert an explicit empty argument object is distinct from the old result without arguments.
	require.Len(t, current, 1)
	require.Equal(t, map[string]any{}, current[0].Facts.ToolArgs)
}

// openOperatorRepo opens a private migrated repository for operator query tests.
func openOperatorRepo(t *testing.T) *Service {
	t.Helper()
	repo, err := New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })
	_, err = repo.writer.ExecContext(t.Context(), `INSERT INTO orchestrators VALUES ('orch-1','verifier',1,0)`)
	require.NoError(t, err)
	return repo
}

// seedOperatorSession inserts a session with controlled path, policy and turn time.
func seedOperatorSession(
	t *testing.T,
	repo *Service,
	id, caller, directory string,
	status state.Status,
	last time.Time,
) {
	t.Helper()
	const insert = `INSERT INTO sessions(
 id,orchestrator_id,local_session_id,agent,backend,driver,caller_id,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 last_turn_at_ms,launch_settings_json,driver_launch_json)
 VALUES(?,'orch-1',?,'reviewer','local','pi_rpc',?, '/authored',?,'',?,1,0,'h','1',1,?,?,?,'{}','{}')`
	ms := last.UnixMilli()
	_, err := repo.writer.ExecContext(t.Context(), insert, id, id, caller, directory, status, ms, ms, ms)
	require.NoError(t, err)
}

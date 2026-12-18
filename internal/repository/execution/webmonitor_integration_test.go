//go:build integration

package execution_test

import (
	"database/sql"
	"fmt"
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

	// Act by listing all projects and reading the nested child via GetWebSession.
	projects, err := repo.ListProjects(t.Context(), nil)
	require.NoError(t, err)
	childRec, found, err := repo.GetWebSession(t.Context(), "sf-nested-child")
	require.NoError(t, err)

	// Assert Git worktree + nested child collapse into one project, non-Git stays separate, and cycle terminates.
	byIdentity := make(map[string]webmonitor.ProjectRow, len(projects))
	for _, p := range projects {
		byIdentity[p.ProjectGitDir+"|"+p.ProjectDir] = p
	}
	require.Len(t, byIdentity, 3)

	alpha := byIdentity[gitDir+"|"]
	require.Equal(t, int64(3), alpha.TotalCount)
	require.Equal(t, int64(1), alpha.ActiveCount)
	require.Equal(t, int64(1), alpha.ErrorCount)
	require.Equal(t, int64(0), alpha.FaultCount)
	require.Equal(t, now.Add(-5*time.Minute), alpha.LatestActivityAt)

	plain := byIdentity["|/srv/plain"]
	require.Equal(t, int64(1), plain.TotalCount)
	require.Equal(t, int64(0), plain.ActiveCount)

	cycle := byIdentity["|/srv/cycle"]
	require.Equal(t, int64(2), cycle.TotalCount)

	require.True(t, found)
	require.Equal(t, gitDir, childRec.ProjectGitDir)
	require.Empty(t, childRec.ProjectDir)
}

// TestWebMonitorFaultOverridesOrderingAndNullLastTurn verifies SQL-level live fault overrides and NULL last_turn_at_ms.
func TestWebMonitorFaultOverridesOrderingAndNullLastTurn(t *testing.T) {
	t.Parallel()
	// Arrange running, faulted-running, stale-fault, and NULL-last-turn sessions inside one project.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	dir := "/srv/faults"

	// Running session whose live write fault overrides status at revision 1 despite four history entries.
	seedWebSession(t, writer, webSeed{
		id:            "sf-running-faulted",
		orchID:        "orch-1",
		localID:       "loc-1",
		agent:         "coder",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "",
		status:        execution.Running,
		lastEventSeq:  4,
		createdAt:     now.Add(-2 * time.Hour),
		updatedAt:     now.Add(-20 * time.Minute),
		lastActivity:  now.Add(-20 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-20 * time.Minute)),
	})
	// Running session with a stale fault (a different execution revision), so it stays running.
	seedWebSession(t, writer, webSeed{
		id:            "sf-running-stale-fault",
		orchID:        "orch-1",
		localID:       "loc-2",
		agent:         "reviewer",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "",
		status:        execution.Running,
		lastEventSeq:  5,
		createdAt:     now.Add(-2 * time.Hour),
		updatedAt:     now.Add(-30 * time.Minute),
		lastActivity:  now.Add(-30 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-30 * time.Minute)),
	})
	// SubmissionFailed session with NULL last_turn_at_ms and newer updated_at_ms.
	seedWebSession(t, writer, webSeed{
		id:            "sf-null-last-turn",
		orchID:        "orch-1",
		localID:       "loc-3",
		agent:         "investigator",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "",
		status:        execution.Error,
		lastEventSeq:  1,
		createdAt:     now.Add(-1 * time.Hour),
		updatedAt:     now.Add(-1 * time.Minute),
		lastActivity:  now.Add(-1 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.None[time.Time](),
	})

	faults := []webmonitor.FaultOverride{
		{SessionID: "sf-running-faulted", Expected: execution.Version{
			Revision:  1,
			AttemptID: 1,
		}, Status: execution.Error},
		{
			SessionID: "sf-running-stale-fault",
			Expected: execution.Version{
				Revision:  5,
				AttemptID: 1,
			},
			Status: execution.Error,
		},
		{SessionID: "sf-null-last-turn", Expected: execution.Version{
			Revision:  1,
			AttemptID: 2,
		}, Status: execution.Error},
	}

	// Act by listing projects, listing all sessions, and filtering by status=error with faults applied.
	projects, err := repo.ListProjects(t.Context(), faults)
	require.NoError(t, err)
	allPage, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.None[execution.Status](),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         50,
		Offset:        0,
		Faults:        faults,
	})
	require.NoError(t, err)
	errPage, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.Some(execution.Error),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         50,
		Offset:        0,
		Faults:        faults,
	})
	require.NoError(t, err)

	// Assert active/error/fault counts, active-first ordering, NULL last_turn_at fallback, and unfiltered roles.
	require.Len(t, projects, 1)
	require.Equal(t, int64(3), projects[0].TotalCount)
	require.Equal(t, int64(1), projects[0].ActiveCount)
	require.Equal(t, int64(2), projects[0].ErrorCount)
	require.Equal(t, int64(1), projects[0].FaultCount)
	require.Equal(t, now.Add(-1*time.Minute), projects[0].LatestActivityAt)

	require.True(t, allPage.Found)
	require.Equal(t, int64(3), allPage.TotalMatching)
	require.False(t, allPage.HasMore)
	require.Equal(t, []string{"coder", "investigator", "reviewer"}, allPage.AvailableRoles)
	// Order: active sf-running-stale-fault first, then inactive sf-null-last-turn (-1m), then sf-running-faulted (-20m).
	require.Len(t, allPage.Sessions, 3)
	require.Equal(t, "sf-running-stale-fault", allPage.Sessions[0].View.ID)
	require.False(t, allPage.Sessions[0].HasWriteFault)
	require.Equal(t, "sf-null-last-turn", allPage.Sessions[1].View.ID)
	require.Equal(t, now.Add(-1*time.Minute), allPage.Sessions[1].LatestActivityAt)
	require.Equal(t, "sf-running-faulted", allPage.Sessions[2].View.ID)
	require.True(t, allPage.Sessions[2].HasWriteFault)

	// Filtering by status=error returns both committed error and fault-overridden error, keeping all available_roles.
	require.Equal(t, int64(2), errPage.TotalMatching)
	require.Equal(t, []string{"coder", "investigator", "reviewer"}, errPage.AvailableRoles)
	require.Len(t, errPage.Sessions, 2)
	require.Equal(t, "sf-null-last-turn", errPage.Sessions[0].View.ID)
	require.Equal(t, "sf-running-faulted", errPage.Sessions[1].View.ID)
}

// TestWebMonitorEscapedSearchPaginationAndEvents checks escaped LIKE search, >20/>48h pagination, and event pages.
func TestWebMonitorEscapedSearchPaginationAndEvents(t *testing.T) {
	t.Parallel()
	// Arrange 25 historical sessions (>48h old), special wildcard characters in descriptions, and committed events.
	repo, writer := openOperatorRepo(t)
	now := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	dir := "/srv/history"

	for i := 1; i <= 25; i++ {
		orchID := fmt.Sprintf("orch-hist-%02d", i)
		seedOrchestrator(t, writer, orchID, mo.None[string]())
		ts := now.Add(-72*time.Hour - time.Duration(i)*time.Minute)
		desc := fmt.Sprintf("ordinary task %02d", i)
		role := "coder"
		switch i {
		case 1:
			desc = `Fix 100%_Done\Path Case`
			role = "reviewer"
		case 2:
			desc = "Fix 100XDonePath Case"
			role = "reviewer"
		}
		seedWebSession(t, writer, webSeed{
			id:            fmt.Sprintf("sf-hist-%02d", i),
			orchID:        orchID,
			localID:       fmt.Sprintf("loc-%02d", i),
			agent:         role,
			initiator:     "orchestrator",
			cwd:           dir,
			physicalCWD:   dir,
			gitCommonDir:  mo.None[string](),
			description:   desc,
			status:        execution.Idle,
			lastEventSeq:  3,
			createdAt:     ts.Add(-time.Minute),
			updatedAt:     ts,
			lastActivity:  ts,
			turnStartedAt: mo.Some(ts.Add(-30 * time.Second)),
			lastTurnAt:    mo.Some(ts),
		})
	}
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

	// Act by querying escaped literal %_\ search, role filter, paginating across 25 old sessions, and reading events.
	searchPage, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.None[execution.Status](),
		Role:          mo.Some("reviewer"),
		Query:         mo.Some(`100%_done\path`),
		Limit:         50,
		Offset:        0,
		Faults:        nil,
	})
	require.NoError(t, err)

	page1, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.None[execution.Status](),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         10,
		Offset:        0,
		Faults:        nil,
	})
	require.NoError(t, err)

	page3, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.None[execution.Status](),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         10,
		Offset:        20,
		Faults:        nil,
	})
	require.NoError(t, err)

	missingProj, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    "/srv/does-not-exist",
		Status:        mo.None[execution.Status](),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         10,
		Offset:        0,
		Faults:        nil,
	})
	require.NoError(t, err)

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

	// Assert literal escaping matched only sf-hist-01, pagination covers all 25 old sessions, and events are bounded.
	require.Equal(t, int64(1), searchPage.TotalMatching)
	require.Len(t, searchPage.Sessions, 1)
	require.Equal(t, "sf-hist-01", searchPage.Sessions[0].View.ID)
	require.Equal(t, []string{"coder", "reviewer"}, searchPage.AvailableRoles)

	require.Equal(t, int64(25), page1.TotalMatching)
	require.Equal(t, int64(25), page1.TotalGroups)
	require.True(t, page1.HasMore)
	require.Len(t, page1.Sessions, 10)
	require.Equal(t, "sf-hist-01", page1.Sessions[0].View.ID)

	require.Equal(t, int64(25), page3.TotalMatching)
	require.Equal(t, int64(25), page3.TotalGroups)
	require.False(t, page3.HasMore)
	require.Len(t, page3.Sessions, 5)
	require.Equal(t, "sf-hist-25", page3.Sessions[4].View.ID)

	require.False(t, missingProj.Found)

	require.True(t, found)
	require.True(t, rec.TurnStartedAt.IsSome())
	require.False(t, missingFound)

	require.Len(t, events, 2)
	require.Equal(t, int64(2), events[0].Seq)
	require.Equal(t, int64(3), events[1].Seq)
}

// TestWebMonitorRootOrchestratorTreeAndFilteredAncestors verifies pagination by root orchestrator groups
// keeps complete subtrees intact and preserves ancestor chains as context-only when filtering a descendant.
func TestWebMonitorRootOrchestratorTreeAndFilteredAncestors(t *testing.T) {
	t.Parallel()

	// Arrange two root orchestrators in one project: orch-tree (parent -> child -> grandchild + sibling) and orch-old.
	repo, writer := openOperatorRepo(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	dir := "/srv/tree-proj"

	seedOrchestrator(t, writer, "orch-tree", mo.None[string]())
	seedOrchestrator(t, writer, "orch-child", mo.Some("sf-parent"))
	seedOrchestrator(t, writer, "orch-grand", mo.Some("sf-child"))
	seedOrchestrator(t, writer, "orch-old", mo.None[string]())

	seedWebSession(t, writer, webSeed{
		id:            "sf-parent",
		orchID:        "orch-tree",
		localID:       "s-1",
		agent:         "investigator",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "Root parent session",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-10 * time.Minute),
		updatedAt:     now.Add(-5 * time.Minute),
		lastActivity:  now.Add(-5 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-5 * time.Minute)),
	})
	seedWebSession(t, writer, webSeed{
		id:            "sf-sibling",
		orchID:        "orch-tree",
		localID:       "s-2",
		agent:         "coder",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "Unrelated sibling",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-9 * time.Minute),
		updatedAt:     now.Add(-4 * time.Minute),
		lastActivity:  now.Add(-4 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-4 * time.Minute)),
	})
	seedWebSession(t, writer, webSeed{
		id:            "sf-child",
		orchID:        "orch-child",
		localID:       "s-1",
		agent:         "analyst",
		initiator:     "investigator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "Intermediate child",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-8 * time.Minute),
		updatedAt:     now.Add(-3 * time.Minute),
		lastActivity:  now.Add(-3 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-3 * time.Minute)),
	})
	seedWebSession(t, writer, webSeed{
		id:            "sf-grandchild",
		orchID:        "orch-grand",
		localID:       "s-1",
		agent:         "extractor",
		initiator:     "analyst",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "Failed leaf task",
		status:        execution.Error,
		lastEventSeq:  1,
		createdAt:     now.Add(-7 * time.Minute),
		updatedAt:     now.Add(-1 * time.Minute),
		lastActivity:  now.Add(-1 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-1 * time.Minute)),
	})
	seedWebSession(t, writer, webSeed{
		id:            "sf-old",
		orchID:        "orch-old",
		localID:       "s-1",
		agent:         "coder",
		initiator:     "orchestrator",
		cwd:           dir,
		physicalCWD:   dir,
		gitCommonDir:  mo.None[string](),
		description:   "Older root orchestrator session",
		status:        execution.Idle,
		lastEventSeq:  1,
		createdAt:     now.Add(-30 * time.Minute),
		updatedAt:     now.Add(-20 * time.Minute),
		lastActivity:  now.Add(-20 * time.Minute),
		turnStartedAt: mo.None[time.Time](),
		lastTurnAt:    mo.Some(now.Add(-20 * time.Minute)),
	})

	// Act by fetching page 1 with limit=1 (one root orchestrator group) and by filtering status=error.
	page1, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.None[execution.Status](),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         1,
		Offset:        0,
		Faults:        nil,
	})
	require.NoError(t, err)

	filtered, err := repo.ListProjectSessions(t.Context(), webmonitor.ProjectSessionsQuery{
		ProjectGitDir: "",
		ProjectDir:    dir,
		Status:        mo.Some(execution.Error),
		Role:          mo.None[string](),
		Query:         mo.None[string](),
		Limit:         10,
		Offset:        0,
		Faults:        nil,
	})
	require.NoError(t, err)

	// Assert page 1 contains all 4 sessions of orch-tree with intact parent links and HasMore=true for orch-old.
	require.Equal(t, int64(5), page1.TotalMatching)
	require.Equal(t, int64(2), page1.TotalGroups)
	require.True(t, page1.HasMore)
	require.Len(t, page1.Sessions, 4)
	byID := make(map[string]webmonitor.SessionRecord, len(page1.Sessions))
	for _, s := range page1.Sessions {
		require.Equal(t, "orch-tree", s.RootOrchestratorID)
		require.False(t, s.ContextOnly)
		byID[s.View.ID] = s
	}
	require.True(t, byID["sf-parent"].ParentSessionID.IsNone())
	require.Equal(t, mo.Some("sf-parent"), byID["sf-child"].ParentSessionID)
	require.Equal(t, mo.Some("sf-child"), byID["sf-grandchild"].ParentSessionID)

	// Assert status=error returns sf-grandchild plus its ancestors as ContextOnly while pruning sf-sibling and sf-old.
	require.Equal(t, int64(1), filtered.TotalMatching)
	require.Equal(t, int64(1), filtered.TotalGroups)
	require.False(t, filtered.HasMore)
	require.Len(t, filtered.Sessions, 3)
	filteredByID := make(map[string]webmonitor.SessionRecord, len(filtered.Sessions))
	for _, s := range filtered.Sessions {
		filteredByID[s.View.ID] = s
	}
	require.False(t, filteredByID["sf-grandchild"].ContextOnly)
	require.True(t, filteredByID["sf-child"].ContextOnly)
	require.True(t, filteredByID["sf-parent"].ContextOnly)
	require.NotContains(t, filteredByID, "sf-sibling")
	require.NotContains(t, filteredByID, "sf-old")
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

//go:build integration

package workflow

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	loader "github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestCompetingChanges verifies single-active-run enforcement per orchestrator, isolation, and revision guards.
func TestCompetingChanges(t *testing.T) {
	t.Parallel()
	// Arrange real grants, two orchestrators, a physical project alias and a serialized database writer.
	root := t.TempDir()
	const mode = 0o600
	cfgFile := filepath.Join(root, "test.conf")
	require.NoError(
		t,
		os.WriteFile(cfgFile, []byte("workflows_dir: ."), mode),
	)
	const graph = `description: Work
stages:
 - {id: first, initial: true, goal: Plan, prompt: Think}
 - {id: last, final: true, goal: Act, prompt: Do}
transitions: [{from: first, to: last, type: advance}]
`
	for _, name := range []string{"work.yml", "other.yml"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(graph), mode))
	}
	cfg, err := loader.Load(cfgFile, nil, nil, nil)
	require.NoError(t, err)
	db, err := sqlite.New(t.Context(), root)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(
			t.Context(),
			`INSERT INTO orchestrators(id, token_hash, initialized_at_ms) VALUES ('orch-1', 'h1', 0), ('orch-2', 'h2', 0)`,
		)
		return execErr
	}))
	s := usecase.New(New(db), live.New(), projectdir.New(hostfile.New()), nil, usecase.ActivationText{})
	actor := delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Agent:               config.Orchestrator,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.Some("orch-1"),
		Depth:               0,
		Origin:              delegation.Origin{},
	}
	peer := delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Agent:               config.Orchestrator,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.Some("orch-2"),
		Depth:               0,
		Origin:              delegation.Origin{},
	}
	alias := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(root, alias))
	start := mcp.Activation{
		Catalog:     cfg.Catalog(),
		CWD:         mo.Some(alias),
		WorkflowID:  "work",
		Description: mo.Some("Primary task"),
		Replace:     mo.None[mcp.Selection](),
	}
	ctx := t.Context()
	const attempts = 8
	caller := mcp.WorkflowCaller{
		CallID:   mo.None[string](),
		Identity: actor,
		Resident: false,
	}
	var changes [attempts]workflow.Run
	var first [attempts]bool
	var errs [attempts]error
	var group sync.WaitGroup
	// Act by racing concurrent activations for the same orchestrator.
	for i := range attempts {
		group.Go(func() {
			changes[i], errs[i] = s.Activate(ctx, caller, start)
		})
	}
	group.Wait()
	// Assert exactly one activation wins and all others are refused with ErrActiveRun.
	var winnerID string
	wins := 0
	for i := range attempts {
		if errs[i] == nil {
			wins++
			winnerID = changes[i].ID
			want := workflow.NewStartEvent(changes[i], workflow.EventActivate)
			want.CreatedAt = want.CreatedAt.Truncate(time.Millisecond)
			require.Equal(t, want, storedEvent(t, New(db), winnerID, 1))
			continue
		}
		require.Empty(t, changes[i])
		var refused workflow.OperationError
		require.ErrorAs(t, errs[i], &refused)
		require.ErrorIs(t, errs[i], workflow.ErrActiveRun)
		require.True(t, refused.Current.IsNone())
	}
	require.Equal(t, 1, wins)
	require.NotEmpty(t, winnerID)

	// Act by starting a parallel standalone run for a different orchestrator in the same directory.
	peerCaller := mcp.WorkflowCaller{
		CallID:   mo.None[string](),
		Identity: peer,
		Resident: false,
	}
	peerChange, err := s.Activate(ctx, peerCaller, mcp.Activation{
		Catalog:     cfg.Catalog(),
		CWD:         mo.Some(alias),
		WorkflowID:  "work",
		Description: mo.Some("Peer task"),
		Replace:     mo.None[mcp.Selection](),
	})
	require.NoError(t, err)
	require.NotEqual(t, winnerID, peerChange.ID)

	// Act by retargeting the alias and searching by physical directory or omitting cwd.
	require.NoError(t, os.Remove(alias))
	require.NoError(t, os.Symlink(t.TempDir(), alias))
	none, err := s.Find(ctx, actor, alias)
	require.NoError(t, err)
	found, err := s.Find(ctx, actor, root)
	require.NoError(t, err)
	foundAll, err := s.Find(ctx, actor, "")
	require.NoError(t, err)
	peerFound, err := s.Find(ctx, peer, root)
	require.NoError(t, err)
	// Assert each orchestrator sees only its own run with its description.
	require.Empty(t, none)
	require.Len(t, found, 1)
	require.Equal(t, winnerID, found[0].ID)
	require.Equal(t, "Primary task", found[0].Description)
	require.Len(t, foundAll, 1)
	require.Equal(t, winnerID, foundAll[0].ID)
	require.Len(t, peerFound, 1)
	require.Equal(t, peerChange.ID, peerFound[0].ID)
	require.Equal(t, "Peer task", peerFound[0].Description)

	selected := mcp.Selection{
		ID:       winnerID,
		Revision: 1,
	}

	// Act by using the right revision with a delegated or foreign orchestrator binding at the storage barrier.
	current, err := s.Inspect(ctx, actor, selected.ID)
	require.NoError(t, err)
	require.NoError(t, current.Exit("wrong scope"))
	for _, wrongOwner := range []usecase.Owner{
		{SessionID: mo.Some("sf-7"), OrchestratorID: mo.None[string]()},
		{SessionID: mo.None[string](), OrchestratorID: mo.Some("orch-2")},
	} {
		changed, saveErr := New(db).Save(ctx, wrongOwner, usecase.Record{
			Origin: actor.Origin,
			Run:    current,
		}, usecase.Change{
			CallID:   mo.None[string](),
			Event:    workflow.NewExitEvent(current),
			Resident: false,
		}, mo.None[workflow.Run]())
		require.NoError(t, saveErr)
		require.False(t, changed)
	}

	// Act on an inaccessible run (from peer orchestrator and delegated session) and a missing run.
	other := actor
	other.Agent = "other"
	other.SessionID = mo.Some("sf-1")
	other.OrchestratorID = mo.None[string]()
	_, hiddenSession := s.Inspect(ctx, other, selected.ID)
	_, hiddenPeer := s.Inspect(ctx, peer, selected.ID)
	_, absent := s.Inspect(ctx, actor, "missing")
	// Assert none of the denials reveal a run or distinguish its existence.
	var rejected workflow.OperationError
	for _, denial := range []error{hiddenSession, hiddenPeer, absent} {
		require.ErrorAs(t, denial, &rejected)
		require.ErrorIs(t, denial, workflow.ErrRunUnavailable)
		require.True(t, rejected.Current.IsNone())
	}

	// Act on the owned revision with an inapplicable ground and a blank exit reason.
	_, moveErr := s.Transition(ctx, caller, mcp.Move{
		Run:    selected,
		To:     "last",
		Basis:  "ready",
		Ground: mo.Some("extra"),
	})
	_, exitErr := s.Exit(ctx, caller, selected, " ")
	// Act on the same definition even after its grant is withdrawn.
	same := start
	same.Replace = mo.Some(selected)
	same.Catalog.Orchestrator = config.Permissions{}
	_, sameErr := s.Activate(ctx, caller, same)
	// Assert the original domain reasons and the unchanged authorized revision survive.
	require.ErrorIs(t, moveErr, workflow.ErrUnexpectedGround)
	require.ErrorIs(t, exitErr, workflow.ErrBlankReason)
	require.ErrorIs(t, sameErr, workflow.ErrSameWorkflow)
	for _, refusal := range []error{moveErr, exitErr, sameErr} {
		require.ErrorAs(t, refusal, &rejected)
		require.Equal(t, selected.Revision, rejected.Current.MustGet().Revision)
		require.Equal(t, selected.ID, rejected.Current.MustGet().ID)
	}

	// Act and assert exactly one move and then one replacement succeed.
	for _, replace := range []bool{false, true} {
		for i := range attempts {
			group.Go(func() {
				if replace {
					changes[i], errs[i] = s.Activate(ctx, caller, mcp.Activation{
						Catalog:     start.Catalog,
						WorkflowID:  "other",
						CWD:         mo.None[string](),
						Description: mo.None[string](),
						Replace:     mo.Some(selected),
					})
				} else {
					move, moveErr := s.Transition(ctx, caller, mcp.Move{
						Run:    selected,
						To:     "last",
						Basis:  "ready",
						Ground: mo.None[string](),
					})
					changes[i], first[i], errs[i] = move.Run, move.FirstVisit, moveErr
				}
			})
		}
		group.Wait()
		wins = 0
		for i, failure := range errs {
			if failure == nil {
				wins++
				event := storedEvent(t, New(db), winnerID, selected.Revision+1)
				require.Equal(t, winnerID, event.RunID)
				require.Equal(t, selected.Revision+1, event.Revision)
				if replace {
					require.Equal(t, workflow.EventReplace, event.Kind)
					require.Equal(t, mo.Some(changes[i].ID), event.SuccessorID)
				} else {
					require.True(t, first[i])
					require.Equal(t, workflow.EventTransition, event.Kind)
				}
				continue
			}
			require.Empty(t, changes[i])
			var refusal workflow.OperationError
			require.ErrorAs(t, failure, &refusal)
			require.ErrorIs(t, failure, workflow.ErrRevisionChanged)
			require.Equal(t, selected.Revision+1, refusal.Current.MustGet().Revision)
		}
		require.Equal(t, 1, wins)
		selected.Revision++
	}
	// Assert the old task links to its only active successor at the original location with inherited description.
	old, err := s.Inspect(ctx, actor, winnerID)
	require.NoError(t, err)
	require.Equal(t, int64(3), old.Revision)
	remaining, err := s.Find(ctx, actor, root)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, old.Successor.MustGet(), remaining[0].ID)
	require.Equal(t, alias, remaining[0].CWD)
	require.Equal(t, "Primary task", remaining[0].Description)
	require.Empty(t, s.RecentFailures())

	// Arrange an idle peer and a request for a missing directory.
	external := start
	external.CWD = mo.Some(filepath.Join(root, "missing"))
	_, err = s.Exit(ctx, peerCaller, mcp.Selection{
		ID:       peerChange.ID,
		Revision: peerChange.Revision,
	}, "done")
	require.NoError(t, err)

	// Act with call correlation but no managed workspace.
	correlated := peerCaller
	correlated.CallID = mo.Some("correlation")
	_, err = s.Activate(ctx, correlated, external)

	// Assert correlation cannot bypass external workspace validation.
	require.ErrorIs(t, err, workflow.ErrWorkflowDirectory)

	// Arrange a fresh activation with a verified managed workspace.
	bound := peerCaller
	bound.Identity.Origin = delegation.Origin{
		Initiator:    config.Orchestrator,
		CWD:          root,
		PhysicalCWD:  root,
		GitCommonDir: mo.None[string](),
	}
	managed := start
	managed.CWD = mo.None[string]()

	// Act without call correlation or a requested directory.
	run, err := s.Activate(ctx, bound, managed)
	require.NoError(t, err)
	active, err := s.Find(ctx, peer, root)

	// Assert the verified workspace is used without re-resolving a directory.
	require.NoError(t, err)
	require.Len(t, active, 1)
	require.Equal(t, run.ID, active[0].ID)
	require.Equal(t, root, active[0].CWD)
}

// storedEvent observes the winner's canonical event after all concurrent changes return.
func storedEvent(t *testing.T, repo *Service, id string, revision int64) workflow.Event {
	t.Helper()
	runs, err := repo.ListOperatorRuns(t.Context(), operator.Scope{}, time.Time{})
	require.NoError(t, err)
	for _, run := range runs {
		if run.RunID == id {
			require.Len(t, run.Events, int(revision))
			return run.Events[revision-1]
		}
	}
	t.Fatalf("run %s missing from operator history", id)
	return workflow.Event{}
}

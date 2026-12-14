//go:build integration

package workflow

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	loader "github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/projectdir"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestCompetingChanges verifies start-key convergence and exactly one committed change per revision.
func TestCompetingChanges(t *testing.T) {
	t.Parallel()
	// Arrange real grants, a physical project alias and a serialized database writer.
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
	cfg, err := loader.Load(cfgFile, nil, nil)
	require.NoError(t, err)
	db, err := sqlite.New(t.Context(), root)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	s := usecase.New(New(db), projectdir.New(), nil, nil)
	var actor session.Identity
	actor.Agent = config.Orchestrator
	alias := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(root, alias))
	start := mcp.Activation{
		Catalog:    cfg.Catalog(),
		CWD:        mo.Some(alias),
		WorkflowID: "work",
		StartKey:   mo.Some("first"),
		Replace:    mo.None[mcp.Selection](),
	}
	ctx := t.Context()
	const attempts = 8
	var ids [attempts]string
	var errs [attempts]error
	var group sync.WaitGroup
	// Act by racing independent requests using the same key.
	for i := range attempts {
		group.Go(func() {
			run, err := s.Activate(ctx, actor, start)
			ids[i], errs[i] = run.ID, err
		})
	}
	group.Wait()
	// Assert every caller received the same durable result.
	require.NotEmpty(t, ids[0])
	for i := range attempts {
		require.NoError(t, errs[i])
		require.Equal(t, ids[0], ids[i])
	}
	// Act by retargeting the alias and then removing it after revocation.
	require.NoError(t, os.Remove(alias))
	require.NoError(t, os.Symlink(t.TempDir(), alias))
	none, err := s.Find(ctx, actor, alias)
	require.NoError(t, err)
	found, err := s.Find(ctx, actor, root)
	require.NoError(t, err)
	retry := start
	retry.Catalog.Orchestrator = config.Permissions{}
	existing, err := s.Activate(ctx, actor, retry)
	require.NoError(t, err)
	require.NoError(t, os.Remove(alias))
	missing, err := s.Activate(ctx, actor, retry)
	// Assert physical finding and exact-string retry have different semantics.
	require.NoError(t, err)
	require.Empty(t, none)
	require.Len(t, found, 1)
	require.Equal(t, ids[0], found[0].ID)
	require.Equal(t, ids[0], existing.ID)
	require.Equal(t, ids[0], missing.ID)
	selected := mcp.Selection{
		ID:       ids[0],
		Revision: 1,
	}
	// Act by reusing the key for a different workflow.
	conflict := start
	conflict.WorkflowID = "other"
	_, err = s.Activate(ctx, actor, conflict)
	// Assert the conflict is distinct from a retry and discloses no run.
	var rejected mcp.WorkflowError
	require.ErrorAs(t, err, &rejected)
	require.ErrorIs(t, err, mcp.ErrStartKeyConflict)
	require.True(t, rejected.Current.IsNone())

	// Act by using the right revision with a delegated binding at the storage barrier.
	wrongScope := mo.Some("sf-7")
	current, err := s.Inspect(ctx, actor, selected.ID)
	require.NoError(t, err)
	require.NoError(t, current.Exit("wrong scope"))
	changed, err := New(db).Save(ctx, wrongScope, usecase.Record{
		Origin: actor.Origin,
		Run:    current,
	}, workflow.NewExitEvent(current), mo.None[workflow.Run]())
	// Assert a delegated save cannot close a standalone run even after a successful read.
	require.NoError(t, err)
	require.False(t, changed)

	// Act on an inaccessible run and a missing run.
	other := actor
	other.Agent = "other"
	other.SessionID = mo.Some("sf-1")
	_, hidden := s.Inspect(ctx, other, selected.ID)
	_, absent := s.Inspect(ctx, actor, "missing")
	// Assert neither error reveals a run or distinguishes its existence.
	for _, denial := range []error{hidden, absent} {
		require.ErrorAs(t, denial, &rejected)
		require.ErrorIs(t, denial, mcp.ErrRunUnavailable)
		require.True(t, rejected.Current.IsNone())
	}

	// Act on the owned revision with an inapplicable ground and a blank exit reason.
	_, _, moveErr := s.Transition(ctx, actor, mcp.Move{
		Run:    selected,
		To:     "last",
		Basis:  "ready",
		Ground: mo.Some("extra"),
	})
	_, exitErr := s.Exit(ctx, actor, selected, " ")
	// Assert the original domain reasons and the unchanged authorized revision survive.
	require.ErrorIs(t, moveErr, workflow.ErrUnexpectedGround)
	require.ErrorIs(t, exitErr, workflow.ErrBlankReason)
	for _, refusal := range []error{moveErr, exitErr} {
		require.ErrorAs(t, refusal, &rejected)
		require.Equal(t, selected.Revision, rejected.Current.MustGet().Revision)
		require.Equal(t, selected.ID, rejected.Current.MustGet().ID)
	}

	// Act and assert exactly one move and then one replacement succeed.
	for _, replace := range []bool{false, true} {
		for i := range attempts {
			group.Go(func() {
				if replace {
					_, errs[i] = s.Activate(ctx, actor, mcp.Activation{
						Catalog:    start.Catalog,
						WorkflowID: "other",
						CWD:        mo.None[string](),
						StartKey:   mo.None[string](),
						Replace:    mo.Some(selected),
					})
				} else {
					_, _, errs[i] = s.Transition(ctx, actor, mcp.Move{
						Run:    selected,
						To:     "last",
						Basis:  "ready",
						Ground: mo.None[string](),
					})
				}
			})
		}
		group.Wait()
		wins := 0
		for _, failure := range errs {
			if failure == nil {
				wins++
				continue
			}
			var refusal mcp.WorkflowError
			require.ErrorAs(t, failure, &refusal)
			require.ErrorIs(t, failure, mcp.ErrRevisionChanged)
			require.Equal(t, selected.Revision+1, refusal.Current.MustGet().Revision)
		}
		require.Equal(t, 1, wins)
		selected.Revision++
	}
	// Assert the old task links to its only active successor at the original location.
	old, err := s.Inspect(ctx, actor, ids[0])
	require.NoError(t, err)
	require.Equal(t, int64(3), old.Revision)
	remaining, err := s.Find(ctx, actor, root)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, old.Successor.MustGet(), remaining[0].ID)
	require.Equal(t, alias, remaining[0].CWD)
	// Act after replacement with the revoked grant and now missing directory.
	closed, err := s.Activate(ctx, actor, retry)
	// Assert the exact retry still returns the predecessor, not its successor.
	require.NoError(t, err)
	require.Equal(t, old, closed)
	require.Empty(t, s.RecentFailures())
}

//go:build integration

package session

import (
	"strconv"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"

	state "github.com/n-r-w/subfleet/internal/domain/session"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// TestSavedAgentReferences checks that a successful reservation makes both opaque payloads visible by driver.
func TestSavedAgentReferences(t *testing.T) {
	t.Parallel()
	// Arrange a private database with generated, native, duplicate, and unrelated prepared bindings.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := New(db, nil)
	now := time.Now()
	const tokenHash = "reference-fixture"
	require.NoError(t, repo.CreateOrchestrator(ctx, session.NewOrchestrator{
		Actor:         state.Identity{},
		TokenHash:     tokenHash,
		InitializedAt: now,
	}))
	owner, err := repo.OrchestratorID(ctx, tokenHash, state.Identity{})
	require.NoError(t, err)
	generated := driver.AgentReference{
		Driver:     driver.TmuxSession,
		Definition: `{"definition":true}`,
		Launch:     `{"launch":1}`,
	}
	native := driver.AgentReference{
		Driver:     driver.TmuxSession,
		Definition: "",
		Launch:     `{"launch":2}`,
	}
	other := driver.AgentReference{
		Driver:     driver.PiRPC,
		Definition: "",
		Launch:     `{"launch":3}`,
	}

	// Act by committing actual session reservations, then reading each driver's saved bindings.
	for i, binding := range []driver.AgentReference{generated, native, generated, other} {
		_, err := repo.CreateSession(ctx, session.NewSession{
			Assignment:   mo.None[workflow.Run](),
			SessionToken: strconv.Itoa(i),
			Owner:        owner,
			CWD:          "/project",
			PhysicalCWD:  "/project",
			GitCommonDir: mo.None[string](),
			Description:  "reserved launch",
			Settings:     session.LaunchSettings{},
			CreatedAt:    now,
			Prepared: session.PreparedLaunch{
				Driver:           binding.Driver,
				Snapshot:         []byte(binding.Launch),
				ManagedAgent:     binding.Definition,
				HandlerID:        "",
				InstalledVersion: "",
			},
		})
		require.NoError(t, err)
	}
	terminal, err := repo.ReadSavedAgentReferences(ctx, driver.TmuxSession)
	require.NoError(t, err)
	pi, err := repo.ReadSavedAgentReferences(ctx, driver.PiRPC)
	require.NoError(t, err)

	// Assert the scoped read preserves the same bindings even before the sessions have live handles.
	require.ElementsMatch(t, []driver.AgentReference{generated, native}, terminal)
	require.Equal(t, []driver.AgentReference{other}, pi)
}

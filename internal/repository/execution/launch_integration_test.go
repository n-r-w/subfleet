//go:build integration

package execution_test

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestReadLaunchAndRecoveryRestoreLaunchMetadata checks the saved launch and acceptance state.
func TestReadLaunchAndRecoveryRestoreLaunchMetadata(t *testing.T) {
	t.Parallel()
	// Arrange a session with a recorded initiator and launch settings.
	db, _ := openStores(t)
	repo := store.New(db, nil)
	created := reserveSession(t, repo)

	// Act by reading the saved launch directly and through recovery.
	saved, _, err := repo.ReadLaunch(t.Context(), created.ID)
	require.NoError(t, err)
	records, err := repo.ReadRecovery(t.Context())
	require.NoError(t, err)

	// Assert direct and recovery reads restore the initiator and launch metadata.
	require.Equal(t, "antigravity-acp", saved.Backend)
	require.False(t, saved.Accepted)
	require.Equal(t, "pi", saved.Initiator)
	require.Equal(t, "gemini-2.5-pro", saved.Model)
	require.Equal(t, "high", saved.Thinking)
	require.Len(t, records, 1)
	require.Equal(t, saved, records[0].Saved)
	require.Equal(t, created, records[0].View)
}

// reserveSession creates a starting session with a saved launch.
func reserveSession(t *testing.T, repo *store.Service) delegation.View {
	t.Helper()
	return reserveSessionAt(t, repo, "/physical")
}

// reserveSessionAt seeds an explicit physical checkout for scenarios that dispatch follow-up input.
func reserveSessionAt(t *testing.T, repo *store.Service, cwd string) delegation.View {
	t.Helper()
	created, err := repo.CreateSession(t.Context(), executionuc.NewSession{
		CallID:      mo.None[string](),
		Reservation: "",
		Assignment:  mo.None[workflow.Run](),

		Owner:        "orch-1",
		CWD:          "/authored",
		PhysicalCWD:  cwd,
		GitCommonDir: mo.None[string](),
		Description:  "review auth",
		Settings: executionuc.LaunchSettings{
			Initiator:      "pi",
			Agent:          "reviewer",
			Depth:          1,
			IdleTTLSeconds: 300,
			Role: config.Agent{
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      config.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "antigravity-acp",
				Description:      "Code reviewer",
				Model:            "gemini-2.5-pro",
				Thinking:         "high",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   300,
				Settings:         nil,
			},
			Backend: config.Backend{
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       "agy",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			ServerSettings: nil,
			ManagedAgent:   "",
		},
		Prepared: executionuc.PreparedLaunch{
			Driver:           driver.ACP,
			HandlerID:        "antigravity-acp",
			InstalledVersion: "1.5.25",
			Snapshot:         []byte(`{}`),
			ManagedAgent:     "",
		},
		CreatedAt: time.Unix(100, 0),
	})
	require.NoError(t, err)
	return created
}

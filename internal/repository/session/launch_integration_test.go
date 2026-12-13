//go:build integration

package session

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// TestReadLaunchAndRecoveryRestoreLaunchMetadata checks the saved launch and credential.
func TestReadLaunchAndRecoveryRestoreLaunchMetadata(t *testing.T) {
	t.Parallel()
	// Arrange a persisted session created with backend, caller, model and thinking settings.
	repo, _ := openOperatorRepo(t)
	created, err := repo.CreateSession(t.Context(), session.NewSession{
		Assignment:   mo.None[workflow.Run](),
		SessionToken: "proof",
		Owner:        "orch-1",
		CWD:          "/authored",
		PhysicalCWD:  "/physical",
		GitCommonDir: mo.None[string](),
		Description:  "review auth",
		Settings: session.LaunchSettings{
			Initiator:      "pi",
			Agent:          "reviewer",
			Depth:          1,
			IdleTTLSeconds: 300,
			Role: config.Agent{
				Type:             config.Subagent,
				Agents:           config.Grants{},
				Workflows:        config.Grants{},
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
		Prepared: session.PreparedLaunch{
			Driver:           driver.ACP,
			HandlerID:        "antigravity-acp",
			InstalledVersion: "1.5.25",
			Snapshot:         []byte(`{}`),
			ManagedAgent:     "",
		},
		CreatedAt: time.Unix(100, 0),
	})
	require.NoError(t, err)

	// Act by reading the saved launch directly and through recovery.
	saved, _, err := repo.ReadLaunch(t.Context(), created.ID)
	require.NoError(t, err)
	records, err := repo.ReadRecovery(t.Context())
	require.NoError(t, err)

	// Assert both paths restore backend, caller, model and thinking metadata.
	require.Equal(t, "antigravity-acp", saved.Backend)
	require.Equal(t, "proof", saved.SessionToken)
	require.Equal(t, "pi", saved.Initiator)
	require.Equal(t, "gemini-2.5-pro", saved.Model)
	require.Equal(t, "high", saved.Thinking)
	require.Len(t, records, 1)
	require.Equal(t, saved, records[0].Saved)
}

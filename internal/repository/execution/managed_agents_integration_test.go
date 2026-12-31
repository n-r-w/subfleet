//go:build integration

package execution

import (
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/registration"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

// TestSavedAgentReferences checks that a successful reservation makes both opaque payloads visible by driver.
func TestSavedAgentReferences(t *testing.T) {
	t.Parallel()
	// Arrange a private database with generated, native, duplicate, and unrelated prepared bindings.
	ctx := t.Context()
	db := OpenSeededTestDB(t, t.TempDir())
	repo := New(db, nil)
	owners := registration.New(db)
	now := time.Now()
	const tokenHash = "reference-fixture"
	require.NoError(t, owners.CreateOrchestrator(ctx, orchestrator.NewOrchestrator{
		ParentSessionID: mo.None[string](),
		TokenHash:       tokenHash,
		InitializedAt:   now,
		CWD:             mo.None[string](),
		PhysicalCWD:     mo.None[string](),
		GitCommonDir:    mo.None[string](),
	}))
	registered, err := owners.VerifyRegistration(ctx, tokenHash, mo.None[string]())
	owner := registered.Owner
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
	for _, binding := range []driver.AgentReference{generated, native, generated, other} {
		_, err := repo.CreateSession(ctx, executionuc.NewSession{
			CallID:      mo.None[string](),
			Reservation: "",
			Assignment:  mo.None[workflow.Run](),

			Owner:        owner,
			CWD:          "/project",
			PhysicalCWD:  "/project",
			GitCommonDir: mo.None[string](),
			Description:  "reserved launch",
			Settings:     executionuc.LaunchSettings{},
			CreatedAt:    now,
			Prepared: executionuc.PreparedLaunch{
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

	// Arrange managed conversations covering reserved-only (settings.ManagedAgent), prepared (LaunchBound),
	// plain un-filtered (no ManagedAgent before LaunchBound), and a prepared chat for another driver.
	acpReservedDef := `{"name":"subfleet-acp-orch-reserved-11111111"}`
	acpPreparedDef := `{"name":"subfleet-acp-orch-prepared-22222222"}`
	acpPreparedSnap := `{"profile":"antigravity","executable":"/bin/agy"}`
	piPreparedSnap := `{"executable":"/bin/pi"}`
	origin := delegation.Origin{
		Initiator:    config.Orchestrator,
		CWD:          "/project",
		PhysicalCWD:  "/project",
		GitCommonDir: mo.None[string](),
	}
	project := workspace.Project{
		MemoryExcluded: false,
		Key:            "project",
		Name:           "project",
		RootPath:       "/project",
		GitCommonDir:   mo.None[string](),
		Explicit:       true,
		DisplayName:    mo.None[string](),
		SetupScript:    mo.None[string](),
		CreatedAtMs:    0,
		UpdatedAtMs:    0,
	}
	acpBackend := config.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "/bin/agy",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	piBackend := config.Backend{
		Driver:    driver.PiRPC,
		Profile:   "",
		Bin:       "/bin/pi",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	reserveManaged := func(opID, digest, verifier, cfgName string, backend config.Backend, managedAgent string) string {
		receipt, _, _, reserveErr := repo.ReserveChat(ctx, chat.Intent{
			ID:     opID,
			Kind:   chat.Create,
			Target: "",
			Digest: digest,
		}, executionuc.Reservation{
			Configuration: cfgName,
			Origin:        origin,
			Project:       project,
			WorktreeID:    mo.None[string](),
			Settings: executionuc.ManagedSettings{
				Choice:         config.ManagedOrchestrator{},
				Backend:        backend,
				ServerSettings: nil,
				IdleTTLSeconds: 0,
				ManagedAgent:   managedAgent,
				LaunchOverride: mo.None[chat.Selection](),
			},
			Run: mo.None[workflow.Run](),
		}, verifier)
		require.NoError(t, reserveErr)
		return receipt.TaskID
	}
	bindLaunch := func(taskID string, prepared executionuc.PreparedLaunch) {
		_, _, changeErr := repo.ChangeChat(
			ctx, taskID, mo.None[chat.Intent](), mo.None[string](),
			func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
				r.Prepared = prepared
				return executionuc.ManagedChange{
					OutputOnly:          false,
					Record:              r,
					Uploads:             nil,
					Bind:                "",
					Title:               "",
					Revoke:              false,
					Event:               execution.LaunchBound,
					Item:                chat.Item{},
					FinishOpen:          "",
					FinishInput:         "",
					Following:           mo.None[executionuc.ManagedRecord](),
					Pending:             mo.None[chat.Message](),
					Restored:            nil,
					Remove:              false,
					ActionResult:        "",
					ActionError:         "",
					CompactionResult:    "",
					CompactionError:     "",
					Workflow:            mo.None[workflow.Run](),
					NewCorrection:       mo.None[chat.Correction](),
					UpdatedCorrection:   mo.None[chat.Correction](),
					AuthorizeCorrection: "",
					PlaceCorrections:    false,
					ReturnedAttempt:     false,
					SaveDefault:         mo.None[executionuc.OrchestratorDefaultUpdate](),
					SaveCatalog:         mo.None[executionuc.OrchestratorCatalogUpdate](),
				}, nil
			},
		)
		require.NoError(t, changeErr)
	}

	// Act by reserving three ACP chats and one Pi chat, then binding prepared launches on one ACP and one Pi chat.
	piTaskID := reserveManaged("op-pi-prepared", "d0", "v0", "orch_pi", piBackend, "")
	bindLaunch(piTaskID, executionuc.PreparedLaunch{
		Driver:           driver.PiRPC,
		HandlerID:        "pi-h1",
		InstalledVersion: "1.12.0",
		Snapshot:         []byte(piPreparedSnap),
		ManagedAgent:     "",
	})
	reserveManaged("op-reserved", "d1", "v1", "orch_reserved", acpBackend, acpReservedDef)
	reserveManaged("op-plain", "d2", "v2", "orch_plain", acpBackend, "")
	acpPreparedTaskID := reserveManaged("op-prepared", "d3", "v3", "orch_prepared", acpBackend, acpPreparedDef)
	bindLaunch(acpPreparedTaskID, executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "h1",
		InstalledVersion: "1.6.6",
		Snapshot:         []byte(acpPreparedSnap),
		ManagedAgent:     acpPreparedDef,
	})

	// Act by reading ACP saved agent references.
	acpRefs, err := repo.ReadSavedAgentReferences(ctx, driver.ACP)
	require.NoError(t, err)

	// Assert reserved-only and prepared ACP chats are returned while plain unlaunched and Pi chats are omitted.
	require.ElementsMatch(t, []driver.AgentReference{
		{Driver: driver.ACP, Definition: acpReservedDef, Launch: ""},
		{Driver: driver.ACP, Definition: acpPreparedDef, Launch: acpPreparedSnap},
	}, acpRefs)
}

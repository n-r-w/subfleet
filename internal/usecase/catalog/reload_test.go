//go:build !integration

package catalog

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestDiscoveryKeepsOneSnapshotAcrossPublication checks that probing an old installation cannot return a new role.
func TestDiscoveryKeepsOneSnapshotAcrossPublication(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an availability check that pauses after receiving the selected installation.
		checker := NewMockAvailabilityChecker(gomock.NewController(t))
		initial, candidate := discoveryConfig("old"), discoveryConfig("new")
		probing, release := make(chan struct{}), make(chan struct{})
		gomock.InOrder(
			checker.EXPECT().CheckAvailability(gomock.Any(), initial.Backends["old"]).DoAndReturn(
				func(context.Context, config.Backend) catalog.Availability {
					close(probing)
					<-release
					return catalog.Availability{}
				},
			),
			checker.EXPECT().CheckAvailability(gomock.Any(), candidate.Backends["new"]).Return(catalog.Availability{}),
		)
		service := New(initial, map[driver.Kind]AvailabilityChecker{driver.PiRPC: checker})
		before := service.Config()
		listed := make(chan []mcpuc.Subagent, 1)
		failures := make(chan error, 1)

		// Act by publishing during the first discovery call and listing again after its probe completes.
		go func() {
			agents, err := service.ListSubagents(t.Context(), delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "orchestrator",
				SessionID:           mo.None[string](),
				OrchestratorID:      mo.None[string](),
				Depth:               0,
			})
			listed <- agents
			failures <- err
		}()
		<-probing
		service.Publish(candidate)
		close(release)
		initialResult := <-listed
		require.NoError(t, <-failures)
		current, err := service.ListSubagents(t.Context(), delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Origin:              delegation.Origin{},
			Agent:               "orchestrator",
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		})

		// Assert each snapshot and discovery belongs to its own publication.
		require.Equal(t, initial, before)
		require.Equal(t, candidate, service.Config())
		require.NoError(t, err)
		require.Equal(t, []mcpuc.Subagent{{
			Name:        "worker",
			Description: "old",
		}}, initialResult)
		require.Equal(t, []mcpuc.Subagent{{
			Name:        "worker",
			Description: "new",
		}}, current)
	})
}

// TestInitCatalogKeepsOneSnapshotAcrossPublication checks that InitCatalog evaluates one atomic snapshot.
func TestInitCatalogKeepsOneSnapshotAcrossPublication(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an availability check that pauses during InitCatalog while a new config is published.
		checker := NewMockAvailabilityChecker(gomock.NewController(t))
		initial, candidate := discoveryConfig("old"), discoveryConfig("new")
		probing, release := make(chan struct{}), make(chan struct{})
		checker.EXPECT().CheckAvailability(gomock.Any(), initial.Backends["old"]).DoAndReturn(
			func(context.Context, config.Backend) catalog.Availability {
				close(probing)
				<-release
				return catalog.Availability{}
			},
		)
		service := New(initial, map[driver.Kind]AvailabilityChecker{driver.PiRPC: checker})
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Origin:              delegation.Origin{},
			Agent:               config.Orchestrator,
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		}
		snapshots := make(chan mcpuc.CatalogSnapshot, 1)
		failures := make(chan error, 1)

		// Act by publishing a new config while InitCatalog is probing the initial snapshot.
		go func() {
			snap, err := service.InitCatalog(t.Context(), actor)
			snapshots <- snap
			failures <- err
		}()
		<-probing
		service.Publish(candidate)
		close(release)
		got := <-snapshots
		require.NoError(t, <-failures)

		// Assert the returned snapshot reflects the initial configuration consistently.
		require.Equal(t, mcpuc.ToolAccess{
			MemoryScope: 0,
			WaitPolicy:  delegation.WaitPolicy{},
			Subagents:   true,
			Workflows:   false,
			Init:        true,
		}, got.Access)
		require.Equal(t, []mcpuc.Subagent{{Name: "worker", Description: "old"}}, got.Subagents)

		// Act with a role that has no subagent access.
		noSubagents := discoveryConfig("none")
		noSubagents.MaxDepth = 0
		service.Publish(noSubagents)
		emptySnap, err := service.InitCatalog(t.Context(), actor)

		// Assert subagent probing is skipped when Subagents access is false.
		require.NoError(t, err)
		require.Equal(t, mcpuc.ToolAccess{
			MemoryScope: 0,
			WaitPolicy:  delegation.WaitPolicy{},
			Subagents:   false,
			Workflows:   false,
			Init:        false,
		}, emptySnap.Access)
		require.Nil(t, emptySnap.Subagents)
	})
}

// TestMemoryAccessFollowsPublication checks reloaded roles and excluded roots are evaluated at discovery.
func TestMemoryAccessFollowsPublication(t *testing.T) {
	t.Parallel()
	// Arrange an enabled catalog that grants one delegated role access to its workspace.
	cfg := discoveryConfig("pi")
	cfg.Memory.Enabled = true
	agent := cfg.Agents["worker"]
	agent.MemoryScope = memory.ScopeWorkspace
	cfg.Agents["worker"] = agent
	service := New(cfg, nil)
	actor := delegation.Identity{
		Agent:               "worker",
		SessionID:           mo.Some("sf-1"),
		OrchestratorID:      mo.None[string](),
		Depth:               1,
		Origin:              delegation.Origin{},
		ManagedRootID:       mo.Some("orch-1"),
		RootProjectKey:      "project",
		RootProjectExcluded: false,
	}

	// Act and assert the live grant is identical in discovery and invocation policy.
	require.Equal(t, memory.ScopeWorkspace, service.ToolAccess(actor).MemoryScope)
	require.Equal(t, memory.ScopeWorkspace, service.MemoryAccess(actor))

	// Act and assert a durable exclusion takes precedence even for a main chat.
	actor.SessionID, actor.RootProjectExcluded = mo.None[string](), true
	require.Equal(t, memory.ScopeNone, service.MemoryAccess(actor))
	actor.RootProjectExcluded = false
	require.Equal(t, memory.ScopeAll, service.MemoryAccess(actor))

	// Act and assert removal of the delegated role revokes its previous grant.
	cfg.Agents = nil
	service.Publish(cfg)
	actor.SessionID = mo.Some("sf-1")
	require.Equal(t, memory.ScopeNone, service.ToolAccess(actor).MemoryScope)
}

// TestManagedLaunchForwardsIsolatedManagedOrchestratorDefinition checks that ManagedLaunch binds only
// the managed orchestrator definition namespace without colliding with a same-named delegated role.
func TestManagedLaunchForwardsIsolatedManagedOrchestratorDefinition(t *testing.T) {
	t.Parallel()

	// Arrange a catalog with both a delegated role and a managed orchestrator sharing the name "worker".
	cfg := discoveryConfig("first")
	cfg.ManagedOrchestrators = map[string]config.ManagedOrchestrator{
		"worker": {
			Backend:        "first",
			Model:          "m1",
			Thinking:       "high",
			Instructions:   "orch rules",
			Tools:          mo.Some([]string{"read_file"}),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
	}
	cfg.ManagedAgents = map[string]string{"worker": `{"name":"subfleet-acp-worker-11111111"}`}
	cfg.ManagedOrchestratorAgents = map[string]string{"worker": `{"name":"subfleet-acp-orch-worker-22222222"}`}
	service := New(cfg, nil)
	revision := service.LaunchOptions().Revision

	// Act by resolving the managed launch for "worker".
	settings, wf, err := service.ManagedLaunch("worker", revision, "")

	// Assert ManagedSettings receives the managed orchestrator definition rather than the delegated role definition.
	require.NoError(t, err)
	require.True(t, wf.IsNone())
	require.JSONEq(t, `{"name":"subfleet-acp-orch-worker-22222222"}`, settings.ManagedAgent)
	require.Equal(t, mo.Some([]string{"read_file"}), settings.Choice.Tools)
}

// discoveryConfig uses one role and a separately named installation in each policy.
func discoveryConfig(installation string) config.Config {
	return config.Config{
		Memory:                    config.MemoryConfig{},
		Port:                      0,
		Web:                       config.WebConfig{},
		StateDir:                  "",
		MaxDepth:                  3,
		IdleTTLSeconds:            100,
		LogLevel:                  "",
		LogMaxSizeMiB:             0,
		LogMaxArchives:            0,
		AutoArchiveAfterDays:      0,
		WorktreesDir:              "",
		WorktreeBranchPrefix:      "",
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator: config.Permissions{
			Agents: config.Grants{
				All:   true,
				Names: nil,
			},
			Workflows: config.Grants{},
		},

		Backends: map[string]config.Backend{
			installation: {
				Driver:    driver.PiRPC,
				Profile:   "",
				Bin:       installation,
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
		},
		Agents: map[string]config.Agent{
			"worker": {
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      config.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          installation,
				Description:      installation,
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
		},
	}
}

// TestBackendsProjectsLiveAvailability includes configured installations without roles in stable order.
func TestBackendsProjectsLiveAvailability(t *testing.T) {
	t.Parallel()
	// Arrange two installations and probe outcomes from the current configuration.
	cfg := discoveryConfig("fixture")
	ready, unavailable := cfg.Backends["fixture"], cfg.Backends["fixture"]
	unavailable.Driver = driver.CodexAppServer
	cfg.Backends["absent"] = unavailable
	ctrl := gomock.NewController(t)
	pi, codex := NewMockAvailabilityChecker(ctrl), NewMockAvailabilityChecker(ctrl)
	failure := errors.New("writing backend is not installed")
	pi.EXPECT().CheckAvailability(t.Context(), ready).Return(catalog.Availability{})
	codex.EXPECT().CheckAvailability(t.Context(), unavailable).Return(catalog.Availability{
		Version:   "",
		HandlerID: "",
		Failure:   failure,
		Warning:   "",
	})
	svc := New(cfg, map[driver.Kind]AvailabilityChecker{ready.Driver: pi, unavailable.Driver: codex})

	// Act by looking up configured backends without probing and then listing the live catalog.
	lookedUp, ok := svc.LookupBackend("absent")
	_, missing := svc.LookupBackend("unknown")
	backends := svc.Backends(t.Context())

	// Assert snapshot lookup matches config directly and live listing preserves raw diagnostic and typed Failure.
	require.True(t, ok)
	require.Equal(t, unavailable, lookedUp)
	require.False(t, missing)
	require.Len(t, backends, 2)
	require.Equal(t, "absent", backends[0].Name)
	require.False(t, backends[0].Available)
	require.Equal(t, mo.Some(failure.Error()), backends[0].Diagnostic)
	require.ErrorIs(t, backends[0].Failure, failure)
	require.Equal(t, "fixture", backends[1].Name)
	require.True(t, backends[1].Available)
	require.True(t, backends[1].Diagnostic.IsNone())
	require.NoError(t, backends[1].Failure)
}

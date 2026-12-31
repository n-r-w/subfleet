//go:build !integration

package catalog

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// TestDiscoveryRequiresCurrentEligibility checks executor eligibility and the shared depth bound.
func TestDiscoveryRequiresCurrentEligibility(t *testing.T) {
	t.Parallel()
	// Arrange a wildcard host and one delegatable role.
	cfg := discoveryConfig("fixture")
	svc := New(cfg, nil)
	actor := delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Origin:              delegation.Origin{},
		Agent:               "orchestrator",
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.None[string](),
		Depth:               0,
	}
	// Act and assert: the external initiator is never a delegation target.
	_, _, err := svc.SelectLaunch(actor, "orchestrator")
	require.Error(t, err)
	// Act with a misplaced credential in a subagent name.
	token := "sfo_" + strings.Repeat("b", 64)
	_, _, err = svc.SelectLaunch(actor, "worker-"+token)
	// Assert a refused launch retains the entire requested name.
	require.ErrorContains(t, err, "worker-"+token)
	// Act at the configured depth limit.
	candidate := discoveryConfig("other")
	candidate.MaxDepth = 0
	svc.Publish(candidate)
	agents, err := svc.ListSubagents(t.Context(), actor)
	// Assert neither discovery nor launch is available.
	require.NoError(t, err)
	require.Empty(t, agents)
	_, _, err = svc.SelectLaunch(actor, "worker")
	require.Error(t, err)
	// Act by removing the requesting identity from an otherwise valid catalog.
	actor.Agent = "reader"
	actor.SessionID = mo.Some("sf-1")
	svc.Publish(cfg)
	agents, err = svc.ListSubagents(t.Context(), actor)
	// Assert an unbound agent cannot borrow the wildcard.
	require.ErrorContains(t, err, "reader")
	require.Nil(t, agents)
}

// TestToolAccessByRoleAndDepth checks that tool family visibility reflects role grants, depth, and catalog state.
func TestToolAccessByRoleAndDepth(t *testing.T) {
	t.Parallel()
	// Arrange a config with roles spanning all four grant combinations and a depth bound of 2.
	var review workflow.Definition
	review.ID = "review"
	var analyst, wfOnly, agOnly, extractor config.Agent
	analyst.Agents = config.Grants{
		All:   false,
		Names: map[string]struct{}{"extractor": {}},
	}
	analyst.Workflows = config.Grants{
		All:   false,
		Names: map[string]struct{}{"review": {}},
	}
	wfOnly.MaxWaitSeconds = mo.Some(300)
	wfOnly.Workflows = config.Grants{
		All:   false,
		Names: map[string]struct{}{"review": {}},
	}
	agOnly.Agents = config.Grants{
		All:   false,
		Names: map[string]struct{}{"extractor": {}},
	}
	cfg := discoveryConfig("fixture")
	cfg.MaxDepth = 2
	cfg.Orchestrator = config.Permissions{
		Agents: config.Grants{
			All:   true,
			Names: nil,
		},
		Workflows: config.Grants{
			All:   true,
			Names: nil,
		},
	}
	cfg.Workflows = map[string]workflow.Definition{"review": review}
	cfg.Agents = map[string]config.Agent{
		"analyst":       analyst,
		"workflow_only": wfOnly,
		"agents_only":   agOnly,
		"extractor":     extractor,
	}
	svc := New(cfg, nil)
	configuredPolicy := delegation.NewWaitPolicy(mo.Some(300 * time.Second))

	cases := []struct {
		name  string
		actor delegation.Identity
		want  mcpuc.ToolAccess
	}{
		{
			name: "orchestrator",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               config.Orchestrator,
				SessionID:           mo.None[string](),
				OrchestratorID:      mo.None[string](),
				Depth:               0,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
		},
		{
			name: "analyst_below_max_depth",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "analyst",
				SessionID:           mo.Some("sf-1"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
		},
		{
			name: "analyst_at_max_depth",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "analyst",
				SessionID:           mo.Some("sf-2"),
				OrchestratorID:      mo.None[string](),
				Depth:               2,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        false,
			},
		},
		{
			name: "workflow_only",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "workflow_only",
				SessionID:           mo.Some("sf-3"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  configuredPolicy,
				Subagents:   false,
				Workflows:   true,
				Init:        false,
			},
		},
		{
			name: "top_level_workflow_only",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "workflow_only",
				SessionID:           mo.None[string](),
				OrchestratorID:      mo.None[string](),
				Depth:               0,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        true,
			},
		},
		{
			name: "agents_only",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "agents_only",
				SessionID:           mo.Some("sf-4"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   false,
				Init:        true,
			},
		},
		{
			name: "extractor",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "extractor",
				SessionID:           mo.Some("sf-5"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   false,
				Init:        false,
			},
		},
		{
			name: "removed_role",
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "removed",
				SessionID:           mo.Some("sf-6"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			want: mcpuc.ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   false,
				Init:        false,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by evaluating discovery and wait limits for the caller.
			got := svc.ToolAccess(tc.actor)
			policy := svc.WaitPolicy(tc.actor)
			// Assert tool access is unchanged and the two paths agree on the caller's ceiling.
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.want.WaitPolicy, policy)
		})
	}

	// Act by disabling the workflow catalog.
	disabled := cfg
	disabled.Workflows = nil
	svcDisabled := New(disabled, nil)
	// Assert workflow tools disappear without changing the delegated role's wait ceiling.
	require.Equal(
		t,
		mcpuc.ToolAccess{
			MemoryScope: 0,
			WaitPolicy:  delegation.WaitPolicy{},
			Subagents:   true,
			Workflows:   false,
			Init:        true,
		},
		svcDisabled.ToolAccess(delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Origin:              delegation.Origin{},
			Agent:               config.Orchestrator,
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		}),
	)
	require.Equal(
		t,
		mcpuc.ToolAccess{
			MemoryScope: 0,
			WaitPolicy:  configuredPolicy,
			Subagents:   false,
			Workflows:   false,
			Init:        false,
		},
		svcDisabled.ToolAccess(delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Origin:              delegation.Origin{},
			Agent:               "workflow_only",
			SessionID:           mo.Some("sf-7"),
			OrchestratorID:      mo.None[string](),
			Depth:               1,
		}),
	)
}

// TestSelectLaunchRejections verifies that SelectLaunch returns structured domain rejection reasons with diagnostics.
func TestSelectLaunchRejections(t *testing.T) {
	t.Parallel()
	// Arrange a catalog with a restricted orchestrator grant and one configured worker.
	restricted := discoveryConfig("fixture")
	restricted.Orchestrator.Agents = config.Grants{
		All:   false,
		Names: map[string]struct{}{"worker": {}},
	}
	unconfigured := discoveryConfig("fixture")
	depthLimited := discoveryConfig("fixture")
	depthLimited.MaxDepth = 1

	cases := []struct {
		name        string
		cfg         config.Config
		actor       delegation.Identity
		target      string
		wantReason  delegation.RejectionReason
		wantMessage string
	}{
		{
			name: "unpermitted_agent",
			cfg:  restricted,
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               config.Orchestrator,
				SessionID:           mo.None[string](),
				OrchestratorID:      mo.None[string](),
				Depth:               0,
			},
			target:      "other",
			wantReason:  delegation.UnavailableRole,
			wantMessage: `agent "orchestrator" is not permitted to start subagent "other"`,
		},
		{
			name: "unconfigured_agent",
			cfg:  unconfigured,
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               config.Orchestrator,
				SessionID:           mo.None[string](),
				OrchestratorID:      mo.None[string](),
				Depth:               0,
			},
			target:      "missing",
			wantReason:  delegation.UnavailableRole,
			wantMessage: `subagent "missing" is not configured`,
		},
		{
			name: "depth_exceeded",
			cfg:  depthLimited,
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               config.Orchestrator,
				SessionID:           mo.None[string](),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			target:      "worker",
			wantReason:  delegation.DelegationDepthExceeded,
			wantMessage: "maximum delegation depth 1 reached (acting agent depth 1)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the catalog service for the test case.
			svc := New(tc.cfg, nil)

			// Act by selecting the launch target.
			_, _, err := svc.SelectLaunch(tc.actor, tc.target)

			// Assert the domain rejection reason and diagnostic error message are preserved.
			require.Error(t, err)
			rejection, ok := errors.AsType[delegation.RejectionError](err)
			require.True(t, ok)
			require.Equal(t, tc.wantReason, rejection.Reason())
			require.EqualError(t, err, tc.wantMessage)
		})
	}
}

// TestManagedLaunchCatalogAndWorkflowOptions checks atomic publication of orchestrators and workflow descriptions.
func TestManagedLaunchCatalogAndWorkflowOptions(t *testing.T) {
	t.Parallel()

	// Arrange a config with two managed orchestrators and two permitted workflows with descriptions.
	var cfg config.Config
	cfg.IdleTTLSeconds = 120
	cfg.Backends = map[string]config.Backend{
		"codex": {Driver: driver.CodexAppServer, Profile: "", Bin: "codex", ExtraArgs: nil, Env: nil, Settings: nil},
	}
	cfg.ManagedOrchestrators = map[string]config.ManagedOrchestrator{
		"zeta": {
			Backend:        "codex",
			Model:          "gpt-5.4",
			Thinking:       "high",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		"alpha": {
			Backend:        "codex",
			Model:          "",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
	}
	var codingDef, reviewDef workflow.Definition
	codingDef.ID, codingDef.Description = "coding", "Implement features"
	reviewDef.ID, reviewDef.Description = "review", "Review changes"
	cfg.Workflows = map[string]workflow.Definition{
		"coding": codingDef,
		"review": reviewDef,
	}
	cfg.Orchestrator = config.Permissions{
		Agents: config.Grants{},
		Workflows: config.Grants{
			All:   false,
			Names: map[string]struct{}{"coding": {}, "review": {}},
		},
	}
	svc := New(cfg, nil)

	// Act by reading LaunchOptions and ManagedLaunchCatalog from the same publication.
	opts := svc.LaunchOptions()
	snap := svc.ManagedLaunchCatalog()

	// Assert both expose identical revision, sorted orchestrators, and structured workflow descriptions.
	require.Equal(t, opts.Revision, snap.Revision)
	require.Equal(t, []string{"alpha", "zeta"}, opts.Names)
	require.Equal(t, []string{"coding", "review"}, opts.Workflows)
	require.Equal(t, opts.WorkflowOptions, snap.WorkflowOptions)
	require.Equal(t, []workbench.WorkflowOption{
		{ID: "coding", Description: "Implement features"},
		{ID: "review", Description: "Review changes"},
	}, snap.WorkflowOptions)
	require.Len(t, snap.Orchestrators, 2)
	require.Equal(t, "alpha", snap.Orchestrators[0].Configuration)
	require.Equal(t, "zeta", snap.Orchestrators[1].Configuration)
	require.Equal(t, "gpt-5.4", snap.Orchestrators[1].Settings.Choice.Model)
	require.Equal(t, 120, snap.Orchestrators[1].Settings.IdleTTLSeconds)
}

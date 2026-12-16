//go:build !integration

package orchestrator

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestIdentifyReservation distinguishes retryable startup from a failed write and a committed acceptance.
func TestIdentifyReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation with no committed input.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	faults := NewMockWriteFaultReader(ctrl)
	svc := New(repo, nil, faults, nil, time.Now)
	const id = "sf-7"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "worker", mo.Some(id), 1
	failure := state.FailureError{
		Code:           "",
		Cause:          errors.New("acceptance write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	fault := state.View{
		ID:          id,
		LocalID:     "",
		Agent:       "",
		Description: "",
		Status:      "",
		LastSeq:     0,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.Some(failure),
	}
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil),
		faults.EXPECT().WriteFault(id).Return(state.View{}, false),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil),
		faults.EXPECT().WriteFault(id).Return(fault, true),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, true, nil),
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-8").Return(state.Identity{}, false, nil),
	)
	// Act before acceptance.
	_, pending := svc.Identify(t.Context(), actor.SessionID)
	// Assert the caller can retry while startup is pending.
	require.Error(t, pending)
	require.Equal(t, mcp.PendingSession.WithDiagnostic(pending.Error()), pending)
	// Act after the write fault.
	_, failed := svc.Identify(t.Context(), actor.SessionID)
	// Assert the refusal is permanent and operators retain the write cause.
	require.ErrorIs(t, failed, failure)
	require.Equal(t, mcp.InvalidSession.WithCause(failure), failed)
	// Act and assert: a later write fault does not invalidate an accepted identity.
	actual, err := svc.Identify(t.Context(), actor.SessionID)
	require.NoError(t, err)
	require.Equal(t, actor, actual)
	// Act and assert: an unknown ID cannot become an external caller.
	_, err = svc.Identify(t.Context(), mo.Some("sf-8"))
	require.Error(t, err)
	require.Equal(t, mcp.InvalidSession.WithDiagnostic(err.Error()), err)
}

// TestIdentifyForDiscoveryReservation verifies that discovery resolves a starting delegated session before acceptance.
func TestIdentifyForDiscoveryReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation that has not accepted its first prompt yet.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	faults := NewMockWriteFaultReader(ctrl)
	svc := New(repo, nil, faults, nil, time.Now)
	const id = "sf-9"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "analyst", mo.Some(id), 1
	failure := state.FailureError{
		Code:           "",
		Cause:          errors.New("acceptance write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	fault := state.View{
		ID:          id,
		LocalID:     "",
		Agent:       "",
		Description: "",
		Status:      "",
		LastSeq:     0,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.Some(failure),
	}
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil),
		faults.EXPECT().WriteFault(id).Return(state.View{}, false),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil),
		faults.EXPECT().WriteFault(id).Return(fault, true),
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-missing").Return(state.Identity{}, false, nil),
	)
	// Act by identifying an external caller.
	external, err := svc.IdentifyForDiscovery(t.Context(), mo.None[string]())
	// Assert external callers resolve to orchestrator without storage access.
	require.NoError(t, err)
	require.Equal(t, testActor(), external)

	// Act by identifying the starting delegated session before first-turn acceptance.
	resolved, err := svc.IdentifyForDiscovery(t.Context(), actor.SessionID)
	// Assert discovery succeeds with the role and depth instead of returning PendingSession.
	require.NoError(t, err)
	require.Equal(t, actor, resolved)

	// Act after the write fault and with an unknown session ID.
	_, failed := svc.IdentifyForDiscovery(t.Context(), actor.SessionID)
	_, unknown := svc.IdentifyForDiscovery(t.Context(), mo.Some("sf-missing"))
	// Assert both are rejected as invalid sessions.
	require.ErrorIs(t, failed, failure)
	require.Equal(t, mcp.InvalidSession.WithCause(failure), failed)
	require.Error(t, unknown)
	require.Equal(t, mcp.InvalidSession.WithDiagnostic(unknown.Error()), unknown)
}

// TestShortOrchestratorToken verifies compact 20-character token generation and SHA-256 verification.
func TestShortOrchestratorToken(t *testing.T) {
	t.Parallel()
	// Arrange an orchestrator repository that stores only the token hash.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	catalog := NewMockCatalog(ctrl)
	svc := New(repo, nil, nil, catalog, time.Now)
	var savedHash string
	repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, record NewOrchestrator) error {
			savedHash = record.TokenHash
			return nil
		},
	)
	catalog.EXPECT().DiscoveryToolAccess(testActor()).Return(ToolAccess{
		Subagents: false,
		Workflows: false,
	})
	// Act by initializing an orchestrator.
	init, err := svc.Initialize(t.Context(), mo.None[string](), mo.None[string]())
	// Assert the issued token uses the compact sfo_ + 16 hex character format.
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(init.Token, ownerPrefix))
	suffix := strings.TrimPrefix(init.Token, ownerPrefix)
	require.Len(t, suffix, 2*bearerBytes)
	require.Len(t, init.Token, len(ownerPrefix)+2*bearerBytes)
	raw, err := hex.DecodeString(suffix)
	require.NoError(t, err)
	require.Len(t, raw, bearerBytes)
	require.Equal(t, tokenVerifier(init.Token), savedHash)
	require.NotEqual(t, init.Token, newBearer())

	// Act by verifying the issued token, an invalid token, and an empty token.
	repo.EXPECT().OrchestratorID(gomock.Any(), savedHash, mo.None[string]()).Return("orch-1", nil)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("sfo_0000000000000000"), mo.None[string]()).Return("", nil)
	actor, err := svc.VerifyOrchestrator(t.Context(), testCredentials(init.Token))
	// Assert the valid short token authorizes the caller and attaches its orchestrator ID.
	require.NoError(t, err)
	expected := testActor()
	expected.OrchestratorID = mo.Some("orch-1")
	require.Equal(t, expected, actor)
	_, rejected := svc.VerifyOrchestrator(t.Context(), testCredentials("sfo_0000000000000000"))
	require.Error(t, rejected)
	require.Equal(t, mcp.InvalidOrchestratorToken.WithDiagnostic(rejected.Error()), rejected)
	_, emptyErr := svc.VerifyOrchestrator(t.Context(), testCredentials(""))
	require.Error(t, emptyErr)
	require.Equal(t, mcp.InvalidOrchestratorToken.WithDiagnostic(emptyErr.Error()), emptyErr)
}

// TestInitializeRecordsRootOrchestratorOrigin verifies root cwd resolution, non-fatal failures, and delegated omission.
func TestInitializeRecordsRootOrchestratorOrigin(t *testing.T) {
	t.Parallel()

	t.Run("root orchestrator records resolved physical_cwd and git_common_dir", func(t *testing.T) {
		t.Parallel()

		// Arrange a root orchestrator initialization with a valid workspace cwd.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		catalog := NewMockCatalog(ctrl)
		svc := New(repo, dirs, nil, catalog, time.Now)

		dirs.EXPECT().ResolveWorkingDirectory("/alias/repo-a").Return("/real/repo-a", nil)
		dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), "/real/repo-a").Return(mo.Some("/real/repo-a/.git"), nil)
		var saved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				saved = record
				return nil
			},
		)

		// Act by initializing with cwd.
		_, err := svc.InitializeForStartup(t.Context(), mo.None[string](), mo.Some("/alias/repo-a"))

		// Assert raw cwd, physical cwd, and git_common_dir are persisted on the orchestrator record.
		require.NoError(t, err)
		require.Equal(t, mo.Some("/alias/repo-a"), saved.CWD)
		require.Equal(t, mo.Some("/real/repo-a"), saved.PhysicalCWD)
		require.Equal(t, mo.Some("/real/repo-a/.git"), saved.GitCommonDir)
	})

	t.Run("invalid cwd and git errors do not fail initialization", func(t *testing.T) {
		t.Parallel()

		// Arrange a failing ResolveWorkingDirectory and a failing ResolveGitCommonDir.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		catalog := NewMockCatalog(ctrl)
		svc := New(repo, dirs, nil, catalog, time.Now)

		dirs.EXPECT().ResolveWorkingDirectory("/missing").Return("", errors.New("not found"))
		var firstSaved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				firstSaved = record
				return nil
			},
		)
		catalog.EXPECT().DiscoveryToolAccess(testActor()).Return(ToolAccess{
			Subagents: false,
			Workflows: false,
		})

		// Act with unreadable cwd.
		_, err := svc.Initialize(t.Context(), mo.None[string](), mo.Some("/missing"))

		// Assert initialization succeeds without recording physical cwd or git dir.
		require.NoError(t, err)
		require.True(t, firstSaved.PhysicalCWD.IsNone())
		require.True(t, firstSaved.GitCommonDir.IsNone())

		// Arrange valid cwd with non-fatal git error.
		dirs.EXPECT().ResolveWorkingDirectory("/non-git").Return("/non-git", nil)
		dirs.EXPECT().
			ResolveGitCommonDir(gomock.Any(), "/non-git").
			Return(mo.None[string](), errors.New("git unavailable"))
		var secondSaved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				secondSaved = record
				return nil
			},
		)
		catalog.EXPECT().DiscoveryToolAccess(testActor()).Return(ToolAccess{
			Subagents: false,
			Workflows: false,
		})

		// Act with valid cwd and failing git probe.
		_, err = svc.Initialize(t.Context(), mo.None[string](), mo.Some("/non-git"))

		// Assert initialization succeeds with physical cwd and absent git dir.
		require.NoError(t, err)
		require.Equal(t, mo.Some("/non-git"), secondSaved.PhysicalCWD)
		require.True(t, secondSaved.GitCommonDir.IsNone())
	})

	t.Run("delegated session ignores cwd and relies on parent_session_id", func(t *testing.T) {
		t.Parallel()

		// Arrange a delegated caller identity.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		catalog := NewMockCatalog(ctrl)
		svc := New(repo, dirs, nil, catalog, time.Now)

		sid := mo.Some("sf-parent")
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-parent").Return(state.Identity{
			Agent:          "analyst",
			Origin:         state.Origin{},
			SessionID:      sid,
			OrchestratorID: mo.None[string](),
			Depth:          1,
		}, true, nil)
		var saved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				saved = record
				return nil
			},
		)

		// Act by initializing for the delegated session with a cwd value.
		_, err := svc.InitializeForStartup(t.Context(), sid, mo.Some("/repo-b"))

		// Assert dirs is not called and orchestrator origin columns remain None.
		require.NoError(t, err)
		require.Equal(t, sid, saved.ParentSessionID)
		require.True(t, saved.CWD.IsNone())
		require.True(t, saved.PhysicalCWD.IsNone())
		require.True(t, saved.GitCommonDir.IsNone())
	})
}

// testCredentials pairs an owner token with the external connection used in orchestrator tests.
func testCredentials(token string) state.Credentials {
	return state.Credentials{
		SessionID: mo.None[string](),
		Token:     token,
	}
}

// testActor is the external initiator.
func testActor() state.Identity {
	return state.Identity{
		Origin:         state.Origin{},
		Agent:          "orchestrator",
		Depth:          0,
		SessionID:      mo.None[string](),
		OrchestratorID: mo.None[string](),
	}
}

// TestInitializeReturnsCatalogsByCallerAccess verifies Initialize gates catalog discovery by caller access.
func TestInitializeReturnsCatalogsByCallerAccess(t *testing.T) {
	t.Parallel()

	designDef := workflow.Definition{
		ID:          "design",
		Description: "Design a feature",
		Prompt:      mo.None[string](),
		Initial:     "",
		Stages:      nil,
		Order:       nil,
		Transitions: nil,
	}
	reviewDef := workflow.Definition{
		ID:          "review",
		Description: "Review a change",
		Prompt:      mo.None[string](),
		Initial:     "",
		Stages:      nil,
		Order:       nil,
		Transitions: nil,
	}
	sharedCatalog := config.WorkflowCatalog{
		Definitions: map[string]workflow.Definition{
			"design": designDef,
			"review": reviewDef,
		},
		Orchestrator: config.Permissions{
			Agents: config.Grants{
				All:   true,
				Names: nil,
			},
			Workflows: config.Grants{
				All:   true,
				Names: nil,
			},
		},
		Agents: map[string]config.Agent{
			"analyst": {
				Permissions: config.Permissions{
					Agents: config.Grants{
						All:   false,
						Names: map[string]struct{}{"reviewer": {}},
					},
					Workflows: config.Grants{
						All:   false,
						Names: map[string]struct{}{"review": {}},
					},
				},
				InitialWorkflow:  mo.None[string](),
				Backend:          "pi",
				Description:      "Analyzes code",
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
			"workflow_only": {
				Permissions: config.Permissions{
					Agents: config.Grants{
						All:   false,
						Names: nil,
					},
					Workflows: config.Grants{
						All:   false,
						Names: map[string]struct{}{"design": {}},
					},
				},
				InitialWorkflow:  mo.None[string](),
				Backend:          "pi",
				Description:      "Runs workflows only",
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
			"agents_only": {
				Permissions: config.Permissions{
					Agents: config.Grants{
						All:   false,
						Names: map[string]struct{}{"worker": {}},
					},
					Workflows: config.Grants{
						All:   false,
						Names: nil,
					},
				},
				InitialWorkflow:  mo.None[string](),
				Backend:          "pi",
				Description:      "Delegates subagents only",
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

	cases := []struct {
		name          string
		boundID       mo.Option[string]
		actor         state.Identity
		access        ToolAccess
		subagents     []Subagent
		catalog       config.WorkflowCatalog
		wantSubagents []mcp.Subagent
		wantWorkflows []workflow.Definition
	}{
		{
			name:    "orchestrator_agents_and_workflows",
			boundID: mo.None[string](),
			actor:   testActor(),
			access: ToolAccess{
				Subagents: true,
				Workflows: true,
			},
			subagents:     []Subagent{{Name: "analyst", Description: "Analyzes code"}},
			catalog:       sharedCatalog,
			wantSubagents: []mcp.Subagent{{Name: "analyst", Description: "Analyzes code"}},
			wantWorkflows: []workflow.Definition{designDef, reviewDef},
		},
		{
			name:    "workflows_only_role",
			boundID: mo.Some("sf-1"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "workflow_only",
				SessionID:      mo.Some("sf-1"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: true,
			},
			subagents:     nil,
			catalog:       sharedCatalog,
			wantSubagents: nil,
			wantWorkflows: []workflow.Definition{designDef},
		},
		{
			name:    "agents_only_role",
			boundID: mo.Some("sf-2"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "agents_only",
				SessionID:      mo.Some("sf-2"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: false,
			},
			subagents:     []Subagent{{Name: "worker", Description: "Runs tasks"}},
			catalog:       config.WorkflowCatalog{},
			wantSubagents: []mcp.Subagent{{Name: "worker", Description: "Runs tasks"}},
			wantWorkflows: nil,
		},
		{
			name:    "delegated_analyst_limited",
			boundID: mo.Some("sf-3"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "analyst",
				SessionID:      mo.Some("sf-3"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: true,
			},
			subagents:     []Subagent{{Name: "reviewer", Description: "Reviews changes"}},
			catalog:       sharedCatalog,
			wantSubagents: []mcp.Subagent{{Name: "reviewer", Description: "Reviews changes"}},
			wantWorkflows: []workflow.Definition{reviewDef},
		},
		{
			name:    "no_access_skips_catalog_queries",
			boundID: mo.Some("sf-4"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "removed",
				SessionID:      mo.Some("sf-4"),
				OrchestratorID: mo.None[string](),
				Depth:          2,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: false,
			},
			subagents:     nil,
			catalog:       sharedCatalog,
			wantSubagents: nil,
			wantWorkflows: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange orchestrator service with caller-specific identity and catalog access.
			ctrl := gomock.NewController(t)
			repo := NewMockRepository(ctrl)
			catalog := NewMockCatalog(ctrl)
			if id, delegated := tc.boundID.Get(); delegated {
				repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(tc.actor, true, nil)
			}
			repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).Return(nil)
			catalog.EXPECT().DiscoveryToolAccess(tc.actor).Return(tc.access)
			if tc.access.Subagents {
				catalog.EXPECT().DiscoverSubagents(gomock.Any(), tc.actor).Return(tc.subagents, nil)
			}
			if tc.access.Workflows {
				catalog.EXPECT().WorkflowCatalog().Return(tc.catalog)
			}
			svc := New(repo, nil, nil, catalog, time.Now)

			// Act by initializing the caller session.
			got, err := svc.Initialize(t.Context(), tc.boundID, mo.None[string]())

			// Assert credential and permitted catalogs are returned without extra catalog calls.
			require.NoError(t, err)
			require.NotEmpty(t, got.Token)
			require.Equal(t, tc.wantSubagents, got.Subagents)
			require.Equal(t, tc.wantWorkflows, got.Workflows)
		})
	}
}

// TestInitializePropagatesSubagentDiscoveryError verifies Initialize returns discovery errors without partial data.
func TestInitializePropagatesSubagentDiscoveryError(t *testing.T) {
	t.Parallel()

	// Arrange an orchestrator whose subagent discovery fails after credential issuance.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	catalog := NewMockCatalog(ctrl)
	discoveryErr := errors.New("probe canceled")
	repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).Return(nil)
	catalog.EXPECT().DiscoveryToolAccess(testActor()).Return(ToolAccess{
		Subagents: true,
		Workflows: true,
	})
	catalog.EXPECT().DiscoverSubagents(gomock.Any(), testActor()).Return(nil, discoveryErr)
	svc := New(repo, nil, nil, catalog, time.Now)

	// Act by initializing.
	got, err := svc.Initialize(t.Context(), mo.None[string](), mo.None[string]())

	// Assert the discovery error is propagated and no partial initialization is returned.
	require.ErrorIs(t, err, discoveryErr)
	require.Empty(t, got.Token)
}

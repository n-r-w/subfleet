//go:build integration

package mcp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestInitReturnsCatalogsByCallerAccess verifies init embeds permitted subagents and workflows for each caller profile.
func TestInitReturnsCatalogsByCallerAccess(t *testing.T) {
	t.Parallel()

	allDefinitions := map[string]workflow.Definition{
		"design": {
			ID:          "design",
			Description: "Design a feature",
			Prompt:      mo.None[string](),
			Initial:     "",
			Stages:      nil,
			Order:       nil,
			Transitions: nil,
		},
		"review": {
			ID:          "review",
			Description: "Review a change",
			Prompt:      mo.None[string](),
			Initial:     "",
			Stages:      nil,
			Order:       nil,
			Transitions: nil,
		},
	}
	sharedCatalog := config.WorkflowCatalog{
		Definitions: allDefinitions,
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
		wantSubagents []subagentOutput
		wantWorkflows []definitionOutput
	}{
		{
			name:    "orchestrator_agents_and_workflows",
			boundID: mo.None[string](),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          config.Orchestrator,
				SessionID:      mo.None[string](),
				OrchestratorID: mo.None[string](),
				Depth:          0,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: true,
			},
			subagents: []Subagent{
				{Name: "analyst", Description: "Analyzes code"},
				{Name: "reviewer", Description: "Reviews changes"},
			},
			catalog: sharedCatalog,
			wantSubagents: []subagentOutput{
				{Name: "analyst", Description: "Analyzes code"},
				{Name: "reviewer", Description: "Reviews changes"},
			},
			wantWorkflows: []definitionOutput{
				{ID: "design", Description: "Design a feature"},
				{ID: "review", Description: "Review a change"},
			},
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
			wantSubagents: []subagentOutput{},
			wantWorkflows: []definitionOutput{
				{ID: "design", Description: "Design a feature"},
			},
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
			subagents: []Subagent{
				{Name: "worker", Description: "Runs tasks"},
			},
			catalog: config.WorkflowCatalog{},
			wantSubagents: []subagentOutput{
				{Name: "worker", Description: "Runs tasks"},
			},
			wantWorkflows: []definitionOutput{},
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
			subagents: []Subagent{
				{Name: "reviewer", Description: "Reviews changes"},
			},
			catalog: sharedCatalog,
			wantSubagents: []subagentOutput{
				{Name: "reviewer", Description: "Reviews changes"},
			},
			wantWorkflows: []definitionOutput{
				{ID: "review", Description: "Review a change"},
			},
		},
		{
			name:    "no_access_returns_empty_arrays",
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
			wantSubagents: []subagentOutput{},
			wantWorkflows: []definitionOutput{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange the MCP controller with role-specific catalog access.
			const token = "sfo_0123456789abcdef"
			mocks := gomock.NewController(t)
			catalog := NewMockCatalogUsecase(mocks)
			orchestrators := NewMockOrchestratorUsecase(mocks)
			orchestrators.EXPECT().Initialize(gomock.Any(), tc.boundID, mo.None[string]()).Return(Initialization{
				Token: token,
				Actor: tc.actor,
			}, nil)
			catalog.EXPECT().ToolAccess(tc.actor).Return(tc.access)
			if tc.access.Subagents {
				catalog.EXPECT().ListSubagents(gomock.Any(), tc.actor).Return(tc.subagents, nil)
			}
			if tc.access.Workflows {
				catalog.EXPECT().WorkflowCatalog().Return(tc.catalog)
			}

			service := New(catalog, orchestrators, nil, nil, nil, "v0.2.0")
			server := httptest.NewServer(service)
			t.Cleanup(server.Close)
			t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			headers := initTestMCPSession(t, ctx, server, tc.boundID, false)

			// Act by calling init.
			const call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"init"}}`
			status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, call)

			// Assert structured payload contains the token and non-null subagents/workflows arrays.
			require.Equal(t, http.StatusOK, status, "%s", body)
			var reply struct {
				Result struct {
					IsError           bool       `json:"isError"`
					StructuredContent initOutput `json:"structuredContent"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(body, &reply))
			require.False(t, reply.Result.IsError)
			require.Equal(t, token, reply.Result.StructuredContent.Token)
			require.NotNil(t, reply.Result.StructuredContent.Subagents)
			require.NotNil(t, reply.Result.StructuredContent.Workflows)
			require.Equal(t, tc.wantSubagents, reply.Result.StructuredContent.Subagents)
			require.Equal(t, tc.wantWorkflows, reply.Result.StructuredContent.Workflows)
		})
	}
}

// TestInitPropagatesSubagentDiscoveryError verifies init returns a tool error if subagent discovery fails.
func TestInitPropagatesSubagentDiscoveryError(t *testing.T) {
	t.Parallel()

	// Arrange an MCP controller whose subagent discovery fails after credential issuance.
	mocks := gomock.NewController(t)
	catalog := NewMockCatalogUsecase(mocks)
	orchestrators := NewMockOrchestratorUsecase(mocks)
	actor := state.Identity{
		Origin:         state.Origin{},
		Agent:          config.Orchestrator,
		SessionID:      mo.None[string](),
		OrchestratorID: mo.None[string](),
		Depth:          0,
	}
	orchestrators.EXPECT().Initialize(gomock.Any(), mo.None[string](), mo.None[string]()).Return(Initialization{
		Token: "sfo_0123456789abcdef",
		Actor: actor,
	}, nil)
	catalog.EXPECT().ToolAccess(actor).Return(ToolAccess{
		Subagents: true,
		Workflows: false,
	})
	catalog.EXPECT().ListSubagents(gomock.Any(), actor).Return(nil, errors.New("probe canceled"))

	service := New(catalog, orchestrators, nil, nil, nil, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	headers := initTestMCPSession(t, ctx, server, mo.None[string](), false)

	// Act by calling init.
	const call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"init"}}`
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, call)

	// Assert init surfaces a tool error rather than partial output.
	require.Equal(t, http.StatusOK, status, "%s", body)
	var reply struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &reply))
	require.True(t, reply.Result.IsError)
}

// TestInitForwardsOptionalCWD verifies MCP init parses optional cwd and passes it to OrchestratorUsecase.Initialize.
func TestInitForwardsOptionalCWD(t *testing.T) {
	t.Parallel()

	// Arrange an MCP controller expecting init with trimmed cwd "/repo-a".
	mocks := gomock.NewController(t)
	catalog := NewMockCatalogUsecase(mocks)
	orchestrators := NewMockOrchestratorUsecase(mocks)
	actor := state.Identity{
		Origin:         state.Origin{},
		Agent:          config.Orchestrator,
		SessionID:      mo.None[string](),
		OrchestratorID: mo.None[string](),
		Depth:          0,
	}
	orchestrators.EXPECT().Initialize(gomock.Any(), mo.None[string](), mo.Some("/repo-a")).Return(Initialization{
		Token: "sfo_0123456789abcdef",
		Actor: actor,
	}, nil)
	catalog.EXPECT().ToolAccess(actor).Return(ToolAccess{
		Subagents: false,
		Workflows: false,
	})

	service := New(catalog, orchestrators, nil, nil, nil, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	headers := initTestMCPSession(t, ctx, server, mo.None[string](), false)

	// Act by calling init with arguments.cwd.
	const call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"init","arguments":{"cwd":" /repo-a "}}}`
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, call)

	// Assert init succeeds with the issued token.
	require.Equal(t, http.StatusOK, status, "%s", body)
	var reply struct {
		Result struct {
			IsError           bool       `json:"isError"`
			StructuredContent initOutput `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &reply))
	require.False(t, reply.Result.IsError)
	require.Equal(t, "sfo_0123456789abcdef", reply.Result.StructuredContent.Token)
}

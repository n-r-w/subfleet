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

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestInitFormatsEmbeddedCatalogsAndEmptyArrays verifies init encodes catalogs and emits non-null empty arrays.
func TestInitFormatsEmbeddedCatalogsAndEmptyArrays(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		boundID       mo.Option[string]
		initResult    Initialization
		wantSubagents []subagentOutput
		wantWorkflows []definitionOutput
	}{
		{
			name:    "populated_catalogs",
			boundID: mo.None[string](),
			initResult: Initialization{
				Token: "sfo_0123456789abcdef",
				Subagents: []Subagent{
					{Name: "analyst", Description: "Analyzes code"},
					{Name: "reviewer", Description: "Reviews changes"},
				},
				Workflows: []workflow.Definition{
					{
						ID:          "design",
						Description: "Design a feature",
						Prompt:      mo.None[string](),
						Initial:     "",
						Stages:      nil,
						Order:       nil,
						Transitions: nil,
					},
					{
						ID:          "review",
						Description: "Review a change",
						Prompt:      mo.None[string](),
						Initial:     "",
						Stages:      nil,
						Order:       nil,
						Transitions: nil,
					},
				},
			},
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
			name:    "nil_catalog_slices_emit_json_empty_arrays",
			boundID: mo.Some("sf-4"),
			initResult: Initialization{
				Token:     "sfo_0123456789abcdef",
				Subagents: nil,
				Workflows: nil,
			},
			wantSubagents: []subagentOutput{},
			wantWorkflows: []definitionOutput{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange the MCP controller with mocked OrchestratorUsecase.Initialize output.
			mocks := gomock.NewController(t)
			catalog := NewMockCatalogUsecase(mocks)
			orchestrators := NewMockOrchestratorUsecase(mocks)
			orchestrators.EXPECT().Initialize(gomock.Any(), tc.boundID, mo.None[string]()).Return(tc.initResult, nil)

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

			// Assert structured payload contains the token and non-null JSON arrays for subagents and workflows.
			require.Equal(t, http.StatusOK, status, "%s", body)
			var reply struct {
				Result struct {
					IsError           bool       `json:"isError"`
					StructuredContent initOutput `json:"structuredContent"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(body, &reply))
			require.False(t, reply.Result.IsError)
			require.Equal(t, tc.initResult.Token, reply.Result.StructuredContent.Token)
			require.NotNil(t, reply.Result.StructuredContent.Subagents)
			require.NotNil(t, reply.Result.StructuredContent.Workflows)
			require.Equal(t, tc.wantSubagents, reply.Result.StructuredContent.Subagents)
			require.Equal(t, tc.wantWorkflows, reply.Result.StructuredContent.Workflows)
		})
	}
}

// TestInitSurfacesOrchestratorError verifies init returns a tool error when OrchestratorUsecase.Initialize fails.
func TestInitSurfacesOrchestratorError(t *testing.T) {
	t.Parallel()

	// Arrange an MCP controller whose orchestrator initialization fails.
	mocks := gomock.NewController(t)
	catalog := NewMockCatalogUsecase(mocks)
	orchestrators := NewMockOrchestratorUsecase(mocks)
	orchestrators.EXPECT().
		Initialize(gomock.Any(), mo.None[string](), mo.None[string]()).
		Return(Initialization{}, errors.New("probe canceled"))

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
	orchestrators.EXPECT().Initialize(gomock.Any(), mo.None[string](), mo.Some("/repo-a")).Return(Initialization{
		Token:     "sfo_0123456789abcdef",
		Subagents: nil,
		Workflows: nil,
	}, nil)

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

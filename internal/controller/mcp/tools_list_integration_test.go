//go:build integration

package mcp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestListToolsFilteredByCallerAccess checks dynamic tools/list filtering across roles and concurrent sessions.
func TestListToolsFilteredByCallerAccess(t *testing.T) {
	t.Parallel()

	// Arrange a shared MCP server with concurrent sessions representing different roles and access levels.
	type roleCase struct {
		name      string
		boundID   mo.Option[string]
		actor     state.Identity
		access    ToolAccess
		wantInit  bool
		wantSub   bool
		wantFlow  bool
		wantCount int
	}
	cases := []roleCase{
		{
			name:    "orchestrator",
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
			wantInit:  true,
			wantSub:   true,
			wantFlow:  true,
			wantCount: 13,
		},
		{
			name:    "analyst",
			boundID: mo.Some("sf-1"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "analyst",
				SessionID:      mo.Some("sf-1"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: true,
			},
			wantInit:  true,
			wantSub:   true,
			wantFlow:  true,
			wantCount: 13,
		},
		{
			name:    "workflow_only",
			boundID: mo.Some("sf-2"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "workflow_only",
				SessionID:      mo.Some("sf-2"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: true,
			},
			wantInit:  false,
			wantSub:   false,
			wantFlow:  true,
			wantCount: 6,
		},
		{
			name:    "agents_only",
			boundID: mo.Some("sf-3"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "agents_only",
				SessionID:      mo.Some("sf-3"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: false,
			},
			wantInit:  true,
			wantSub:   true,
			wantFlow:  false,
			wantCount: 7,
		},
		{
			name:    "extractor",
			boundID: mo.Some("sf-4"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "extractor",
				SessionID:      mo.Some("sf-4"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: false,
			},
			wantInit:  false,
			wantSub:   false,
			wantFlow:  false,
			wantCount: 0,
		},
	}

	mocks := gomock.NewController(t)
	catalog := NewMockCatalogUsecase(mocks)
	orchestrators := NewMockOrchestratorUsecase(mocks)
	for _, tc := range cases {
		orchestrators.EXPECT().IdentifyForDiscovery(gomock.Any(), tc.boundID).Return(tc.actor, nil).AnyTimes()
		catalog.EXPECT().ToolAccess(tc.actor).Return(tc.access).AnyTimes()
	}

	service := New(catalog, orchestrators, nil, nil, nil, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	// Act by listing tools across all roles concurrently to verify no shared slice mutation.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	const iterations = 4
	var wg sync.WaitGroup
	for _, tc := range cases {
		wg.Go(func() {
			headers := initTestMCPSession(t, ctx, server, tc.boundID, false)
			const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
			for range iterations {
				status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, listTools)
				// Assert each role receives only its permitted tool families and a non-null tools array.
				require.Equal(t, http.StatusOK, status, "%s: %s", tc.name, body)
				var listed struct {
					Result struct {
						Tools []mcp.Tool `json:"tools"`
					} `json:"result"`
				}
				require.NoError(t, json.Unmarshal(body, &listed), "%s: %s", tc.name, body)
				require.NotNil(t, listed.Result.Tools, "%s: %s", tc.name, body)
				require.Len(t, listed.Result.Tools, tc.wantCount, "%s: %s", tc.name, body)
				names := make([]string, 0, len(listed.Result.Tools))
				for i := range listed.Result.Tools {
					name := listed.Result.Tools[i].Name
					names = append(names, name)
					if !tc.wantSub {
						require.False(t, strings.HasPrefix(name, subagentPrefix), "%s leaked %s", tc.name, name)
					}
					if !tc.wantFlow {
						require.False(t, strings.HasPrefix(name, workflowPrefix), "%s leaked %s", tc.name, name)
					}
				}
				require.Equal(t, tc.wantInit, slices.Contains(names, toolInit), "%s init visibility", tc.name)
				if tc.wantSub {
					require.True(
						t,
						slices.Contains(names, toolListSubagents),
						"%s missing %s",
						tc.name,
						toolListSubagents,
					)
				}
				if tc.wantFlow {
					require.True(
						t,
						slices.Contains(names, toolWorkflowList),
						"%s missing %s",
						tc.name,
						toolWorkflowList,
					)
				}
			}
		})
	}
	wg.Wait()

	// Act by verifying top-level orchestrator with workflows-only and with no grants independently.
	for _, tc := range []roleCase{
		{
			name:    "orchestrator_workflows_only",
			boundID: mo.None[string](),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          config.Orchestrator,
				SessionID:      mo.None[string](),
				OrchestratorID: mo.None[string](),
				Depth:          0,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: true,
			},
			wantInit:  true,
			wantSub:   false,
			wantFlow:  true,
			wantCount: 7,
		},
		{
			name:    "orchestrator_none",
			boundID: mo.None[string](),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          config.Orchestrator,
				SessionID:      mo.None[string](),
				OrchestratorID: mo.None[string](),
				Depth:          0,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: false,
			},
			wantInit:  false,
			wantSub:   false,
			wantFlow:  false,
			wantCount: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			subMocks := gomock.NewController(t)
			subCatalog := NewMockCatalogUsecase(subMocks)
			subOrchestrators := NewMockOrchestratorUsecase(subMocks)
			subOrchestrators.EXPECT().IdentifyForDiscovery(gomock.Any(), tc.boundID).Return(tc.actor, nil).AnyTimes()
			subCatalog.EXPECT().ToolAccess(tc.actor).Return(tc.access).AnyTimes()
			subSvc := New(subCatalog, subOrchestrators, nil, nil, nil, "v0.2.0")
			subSrv := httptest.NewServer(subSvc)
			t.Cleanup(subSrv.Close)
			t.Cleanup(func() { require.NoError(t, subSvc.CloseSessions()) })

			subCtx, subCancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer subCancel()
			headers := initTestMCPSession(t, subCtx, subSrv, tc.boundID, false)
			const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
			status, _, body := sendMCPRequest(t, subCtx, subSrv, http.MethodPost, headers, listTools)
			require.Equal(t, http.StatusOK, status, "%s: %s", tc.name, body)
			var listed struct {
				Result struct {
					Tools []mcp.Tool `json:"tools"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(body, &listed), "%s: %s", tc.name, body)
			require.NotNil(t, listed.Result.Tools)
			require.Len(t, listed.Result.Tools, tc.wantCount, "%s: %s", tc.name, body)
			names := make([]string, 0, len(listed.Result.Tools))
			for i := range listed.Result.Tools {
				names = append(names, listed.Result.Tools[i].Name)
			}
			require.Equal(t, tc.wantInit, slices.Contains(names, toolInit))
			require.Equal(t, tc.wantFlow, slices.Contains(names, toolWorkflowList))
			require.Equal(t, tc.wantSub, slices.Contains(names, toolListSubagents))
		})
	}
}

// TestListToolsManagedByHooks verifies that ManagedByHooksHeader hides init, subagent_list, and workflow_list
// across all caller roles while leaving other permitted tools and empty-role responses intact.
func TestListToolsManagedByHooks(t *testing.T) {
	t.Parallel()

	type roleCase struct {
		name      string
		boundID   mo.Option[string]
		actor     state.Identity
		access    ToolAccess
		wantSub   bool
		wantFlow  bool
		wantCount int
	}
	cases := []roleCase{
		{
			name:    "orchestrator",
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
			wantSub:   true,
			wantFlow:  true,
			wantCount: 10,
		},
		{
			name:    "analyst",
			boundID: mo.Some("sf-1"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "analyst",
				SessionID:      mo.Some("sf-1"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: true,
			},
			wantSub:   true,
			wantFlow:  true,
			wantCount: 10,
		},
		{
			name:    "workflow_only",
			boundID: mo.Some("sf-2"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "workflow_only",
				SessionID:      mo.Some("sf-2"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: true,
			},
			wantSub:   false,
			wantFlow:  true,
			wantCount: 5,
		},
		{
			name:    "agents_only",
			boundID: mo.Some("sf-3"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "agents_only",
				SessionID:      mo.Some("sf-3"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: true,
				Workflows: false,
			},
			wantSub:   true,
			wantFlow:  false,
			wantCount: 5,
		},
		{
			name:    "orchestrator_workflows_only",
			boundID: mo.None[string](),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          config.Orchestrator,
				SessionID:      mo.None[string](),
				OrchestratorID: mo.None[string](),
				Depth:          0,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: true,
			},
			wantSub:   false,
			wantFlow:  true,
			wantCount: 5,
		},
		{
			name:    "extractor",
			boundID: mo.Some("sf-4"),
			actor: state.Identity{
				Origin:         state.Origin{},
				Agent:          "extractor",
				SessionID:      mo.Some("sf-4"),
				OrchestratorID: mo.None[string](),
				Depth:          1,
			},
			access: ToolAccess{
				Subagents: false,
				Workflows: false,
			},
			wantSub:   false,
			wantFlow:  false,
			wantCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange an MCP server for the role.
			mocks := gomock.NewController(t)
			catalog := NewMockCatalogUsecase(mocks)
			orchestrators := NewMockOrchestratorUsecase(mocks)
			orchestrators.EXPECT().IdentifyForDiscovery(gomock.Any(), tc.boundID).Return(tc.actor, nil).AnyTimes()
			catalog.EXPECT().ToolAccess(tc.actor).Return(tc.access).AnyTimes()

			service := New(catalog, orchestrators, nil, nil, nil, "v0.2.0")
			server := httptest.NewServer(service)
			t.Cleanup(server.Close)
			t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			// Act: initialize session and list tools with ManagedByHooksHeader enabled.
			headers := initTestMCPSession(t, ctx, server, tc.boundID, true)
			const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
			status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, listTools)

			// Assert discovery tools are hidden and only permitted working tools remain.
			require.Equal(t, http.StatusOK, status, "%s: %s", tc.name, body)
			var listed struct {
				Result struct {
					Tools []mcp.Tool `json:"tools"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(body, &listed), "%s: %s", tc.name, body)
			require.NotNil(t, listed.Result.Tools)
			require.Len(t, listed.Result.Tools, tc.wantCount, "%s: %s", tc.name, body)
			names := make([]string, 0, len(listed.Result.Tools))
			for i := range listed.Result.Tools {
				name := listed.Result.Tools[i].Name
				names = append(names, name)
				if !tc.wantSub {
					require.False(t, strings.HasPrefix(name, subagentPrefix), "%s leaked %s", tc.name, name)
				}
				if !tc.wantFlow {
					require.False(t, strings.HasPrefix(name, workflowPrefix), "%s leaked %s", tc.name, name)
				}
			}
			require.NotContains(t, names, toolInit)
			require.NotContains(t, names, toolListSubagents)
			require.NotContains(t, names, toolWorkflowList)
		})
	}

	t.Run("invalid header value rejected", func(t *testing.T) {
		t.Parallel()

		// Arrange an MCP server and a request with an invalid ManagedByHooksHeader value.
		mocks := gomock.NewController(t)
		service := New(NewMockCatalogUsecase(mocks), NewMockOrchestratorUsecase(mocks), nil, nil, nil, "v0.2.0")
		server := httptest.NewServer(service)
		t.Cleanup(server.Close)
		t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		headers := make(http.Header)
		headers.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
		headers.Set(mcpwire.ManagedByHooksHeader, "yes")

		// Act & Assert the invalid header value is rejected with HTTP 400.
		const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
			`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
		status, _, _ := sendMCPRequest(t, ctx, server, http.MethodPost, headers, handshake)
		require.Equal(t, http.StatusBadRequest, status)
	})
}

// TestListToolsIdentityFailures checks protocol error mapping when caller discovery fails.
func TestListToolsIdentityFailures(t *testing.T) {
	t.Parallel()

	// Arrange two delegated sessions: one rejected as invalid and one failing with a storage error.
	mocks := gomock.NewController(t)
	catalog := NewMockCatalogUsecase(mocks)
	orchestrators := NewMockOrchestratorUsecase(mocks)
	const invalidID, brokenID = "sf-91", "sf-92"
	orchestrators.EXPECT().
		IdentifyForDiscovery(gomock.Any(), mo.Some(invalidID)).
		Return(state.Identity{}, InvalidSession.WithDiagnostic("unknown session"))
	orchestrators.EXPECT().
		IdentifyForDiscovery(gomock.Any(), mo.Some(brokenID)).
		Return(state.Identity{}, errors.New("sqlite locked"))

	service := New(catalog, orchestrators, nil, nil, nil, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`

	// Act by requesting tools/list on the invalid session.
	invalidHeaders := initTestMCPSession(t, ctx, server, mo.Some(invalidID), false)
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, invalidHeaders, listTools)
	// Assert invalid sessions receive InvalidParams without leaking internal diagnostics.
	require.Equal(t, http.StatusOK, status, "%s", body)
	var rpcErr struct {
		Error jsonrpc.Error `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &rpcErr))
	require.Equal(t, int64(jsonrpc.CodeInvalidParams), rpcErr.Error.Code)
	require.NotContains(t, rpcErr.Error.Message, "unknown session")

	// Act by requesting tools/list on the session with a storage error.
	brokenHeaders := initTestMCPSession(t, ctx, server, mo.Some(brokenID), false)
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, brokenHeaders, listTools)
	// Assert storage failures receive InternalError without leaking the SQLite error.
	require.Equal(t, http.StatusOK, status, "%s", body)
	rpcErr = struct {
		Error jsonrpc.Error `json:"error"`
	}{}
	require.NoError(t, json.Unmarshal(body, &rpcErr))
	require.Equal(t, int64(jsonrpc.CodeInternalError), rpcErr.Error.Code)
	require.NotContains(t, rpcErr.Error.Message, "sqlite locked")
}

// initTestMCPSession performs the MCP initialize handshake and returns headers for subsequent requests.
func initTestMCPSession(
	t *testing.T,
	ctx context.Context,
	server *httptest.Server,
	boundID mo.Option[string],
	managedByHooks bool,
) http.Header {
	t.Helper()
	headers := make(http.Header)
	headers.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	if id, present := boundID.Get(); present {
		headers.Set(mcpwire.DelegatedSessionHeader, id)
	}
	if managedByHooks {
		headers.Set(mcpwire.ManagedByHooksHeader, mcpwire.ManagedByHooksValue)
	}
	const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
		`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	status, reply, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, handshake)
	require.Equal(t, http.StatusOK, status, "%s", body)
	session := reply.Get(sessionHeader)
	require.NotEmpty(t, session)
	headers.Set(sessionHeader, session)
	const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, initialized)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	return headers
}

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
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestListToolsFilteredByCallerAccess checks dynamic tools/list filtering across roles and concurrent sessions.
func TestListToolsFilteredByCallerAccess(t *testing.T) {
	t.Parallel()

	// Arrange a shared MCP server with concurrent sessions representing different roles and access levels.
	type roleCase struct {
		name      string
		boundID   mo.Option[string]
		actor     delegation.Identity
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
			wantInit:  true,
			wantSub:   true,
			wantFlow:  true,
			wantCount: 13,
		},
		{
			name:    "analyst",
			boundID: mo.Some("sf-1"),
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
			wantInit:  true,
			wantSub:   true,
			wantFlow:  true,
			wantCount: 13,
		},
		{
			name:    "workflow_only",
			boundID: mo.Some("sf-2"),
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "workflow_only",
				SessionID:           mo.Some("sf-2"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        false,
			},
			wantInit:  false,
			wantSub:   false,
			wantFlow:  true,
			wantCount: 6,
		},
		{
			name:    "agents_only",
			boundID: mo.Some("sf-3"),
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "agents_only",
				SessionID:           mo.Some("sf-3"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   false,
				Init:        true,
			},
			wantInit:  true,
			wantSub:   true,
			wantFlow:  false,
			wantCount: 7,
		},
		{
			name:    "extractor",
			boundID: mo.Some("sf-4"),
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "extractor",
				SessionID:           mo.Some("sf-4"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   false,
				Init:        false,
			},
			wantInit:  false,
			wantSub:   false,
			wantFlow:  false,
			wantCount: 0,
		},
	}

	mocks := gomock.NewController(t)
	usecase := NewMockUsecase(mocks)
	for _, tc := range cases {
		usecase.EXPECT().ToolAccess(gomock.Any(), tc.boundID, gomock.Any()).Return(tc.access, nil).AnyTimes()
	}

	service := New(usecase, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	// Act by listing tools across all roles concurrently to verify no shared slice mutation.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        true,
			},
			wantInit:  true,
			wantSub:   false,
			wantFlow:  true,
			wantCount: 7,
		},
		{
			name:    "orchestrator_none",
			boundID: mo.None[string](),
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   false,
				Init:        false,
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
			subUsecase := NewMockUsecase(subMocks)
			subUsecase.EXPECT().ToolAccess(gomock.Any(), tc.boundID, gomock.Any()).Return(tc.access, nil).AnyTimes()
			subSvc := New(subUsecase, "v0.2.0")
			subSrv := httptest.NewServer(subSvc)
			t.Cleanup(subSrv.Close)
			t.Cleanup(func() { require.NoError(t, subSvc.CloseSessions()) })

			subCtx, subCancel := context.WithTimeout(t.Context(), 20*time.Second)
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
		actor     delegation.Identity
		access    ToolAccess
		wantSub   bool
		wantFlow  bool
		wantCount int
	}
	cases := []roleCase{
		{
			name:    "orchestrator",
			boundID: mo.None[string](),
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
			wantSub:   true,
			wantFlow:  true,
			wantCount: 10,
		},
		{
			name:    "analyst",
			boundID: mo.Some("sf-1"),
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
			wantSub:   true,
			wantFlow:  true,
			wantCount: 10,
		},
		{
			name:    "workflow_only",
			boundID: mo.Some("sf-2"),
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "workflow_only",
				SessionID:           mo.Some("sf-2"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        false,
			},
			wantSub:   false,
			wantFlow:  true,
			wantCount: 5,
		},
		{
			name:    "agents_only",
			boundID: mo.Some("sf-3"),
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "agents_only",
				SessionID:           mo.Some("sf-3"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   false,
				Init:        true,
			},
			wantSub:   true,
			wantFlow:  false,
			wantCount: 5,
		},
		{
			name:    "orchestrator_workflows_only",
			boundID: mo.None[string](),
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
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        true,
			},
			wantSub:   false,
			wantFlow:  true,
			wantCount: 5,
		},
		{
			name:    "extractor",
			boundID: mo.Some("sf-4"),
			actor: delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Origin:              delegation.Origin{},
				Agent:               "extractor",
				SessionID:           mo.Some("sf-4"),
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			},
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   false,
				Init:        false,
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
			usecase := NewMockUsecase(mocks)
			usecase.EXPECT().ToolAccess(gomock.Any(), tc.boundID, gomock.Any()).Return(tc.access, nil).AnyTimes()

			service := New(usecase, "v0.2.0")
			server := httptest.NewServer(service)
			t.Cleanup(server.Close)
			t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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
		service := New(NewMockUsecase(mocks), "v0.2.0")
		server := httptest.NewServer(service)
		t.Cleanup(server.Close)
		t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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
	usecase := NewMockUsecase(mocks)
	const invalidID, brokenID = "sf-91", "sf-92"
	usecase.EXPECT().
		ToolAccess(gomock.Any(), mo.Some(invalidID), gomock.Any()).
		Return(ToolAccess{}, delegation.InvalidSession.WithDiagnostic("unknown session"))
	usecase.EXPECT().
		ToolAccess(gomock.Any(), mo.Some(brokenID), gomock.Any()).
		Return(ToolAccess{}, errors.New("sqlite locked"))

	service := New(usecase, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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

// TestListToolsAnnotationsAndWaitSchema checks MCP ToolAnnotations across caller modes
// and machine-readable JSON Schema constraints for subagent_wait.
func TestListToolsAnnotationsAndWaitSchema(t *testing.T) {
	t.Parallel()

	// Arrange an MCP server serving both an external orchestrator and a managed chat principal.
	const proof = "managed-proof"
	mocks := gomock.NewController(t)
	usecase := NewMockUsecase(mocks)
	access := ToolAccess{
		MemoryScope: 0,
		WaitPolicy:  delegation.WaitPolicy{},
		Subagents:   true,
		Workflows:   true,
		Init:        true,
	}
	usecase.EXPECT().ToolAccess(gomock.Any(), mo.None[string](), gomock.Any()).Return(access, nil).AnyTimes()
	usecase.EXPECT().VerifyBinding(gomock.Any(), proof).Return(ManagedPrincipal{
		Binding: delegation.ManagedBinding{
			Owner:             "orch-1",
			Epoch:             1,
			AutomaticDelivery: false,
		},
		HasRuns:     false,
		HasSessions: false,
		ToolsListed: func([]string) {},
		WaitPolicy:  delegation.WaitPolicy{},
	}, nil).AnyTimes()

	service := New(usecase, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`

	type listedResponse struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
	}

	// Act: list tools for the managed chat first to verify its override does not mutate ordinary init.
	managedHeaders := make(http.Header)
	managedHeaders.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	managedHeaders.Set(mcpwire.ManagedProofHeader, proof)
	const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
		`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	status, reply, body := sendMCPRequest(t, ctx, server, http.MethodPost, managedHeaders, handshake)
	require.Equal(t, http.StatusOK, status, "%s", body)
	managedHeaders.Set(sessionHeader, reply.Get(sessionHeader))
	const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, managedHeaders, initialized)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, managedHeaders, listTools)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var managedListed listedResponse
	require.NoError(t, json.Unmarshal(body, &managedListed), "%s", body)

	// Assert managed init exposes read-only annotations.
	managedTools := make(map[string]mcp.Tool, len(managedListed.Result.Tools))
	for i := range managedListed.Result.Tools {
		tool := managedListed.Result.Tools[i]
		managedTools[tool.Name] = tool
	}
	require.Contains(t, managedTools, toolInit)
	require.Equal(t, readOnlyAnnotations(), managedTools[toolInit].Annotations)

	// Act: list tools for an external orchestrator.
	externalHeaders := initTestMCPSession(t, ctx, server, mo.None[string](), false)
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, externalHeaders, listTools)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var externalListed listedResponse
	require.NoError(t, json.Unmarshal(body, &externalListed), "%s", body)

	// Assert all 13 external tools expose their expected ToolAnnotations.
	wantAnnotations := map[string]*mcp.ToolAnnotations{
		toolInit:          writeAnnotations(false, false, false),
		toolListSubagents: readOnlyAnnotations(),
		toolStart:         writeAnnotations(true, false, true),
		toolSend:          writeAnnotations(true, false, true),
		toolStatus:        readOnlyAnnotations(),
		toolWait:          readOnlyAnnotations(),
		toolStop:          writeAnnotations(true, true, false),
		toolWorkflowList:  readOnlyAnnotations(),
		toolActivate:      writeAnnotations(true, false, false),
		toolFind:          readOnlyAnnotations(),
		toolInspect:       readOnlyAnnotations(),
		toolTransition:    writeAnnotations(false, false, false),
		toolExit:          writeAnnotations(true, false, false),
	}
	require.Len(t, externalListed.Result.Tools, len(wantAnnotations))
	var waitTool mcp.Tool
	for i := range externalListed.Result.Tools {
		tool := externalListed.Result.Tools[i]
		want, ok := wantAnnotations[tool.Name]
		require.True(t, ok, "unexpected tool %s", tool.Name)
		require.Equal(t, want, tool.Annotations, "annotations for %s", tool.Name)
		if tool.Name == toolWait {
			waitTool = tool
		}
	}

	// Assert subagent_wait exposes machine-readable JSON Schema constraints.
	rawSchema, err := json.Marshal(waitTool.InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties struct {
			SessionIDs struct {
				MinItems int `json:"minItems"`
			} `json:"session_ids"`
			Mode           *struct{} `json:"mode"`
			TimeoutSeconds struct {
				Default          int  `json:"default"`
				ExclusiveMinimum *int `json:"exclusiveMinimum"`
			} `json:"timeout_seconds"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(rawSchema, &schema), "%s", rawSchema)
	require.Equal(t, 1, schema.Properties.SessionIDs.MinItems)
	require.Nil(t, schema.Properties.Mode)
	require.Equal(t, 1800, schema.Properties.TimeoutSeconds.Default)
	require.NotNil(t, schema.Properties.TimeoutSeconds.ExclusiveMinimum)
	require.Zero(t, *schema.Properties.TimeoutSeconds.ExclusiveMinimum)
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

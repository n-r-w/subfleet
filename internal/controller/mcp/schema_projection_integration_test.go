//go:build integration

package mcp

import (
	"context"
	"encoding/json/v2"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestListToolsProjectsCallerSchemas checks that tools/list tailors init and workflow schemas per caller mode
// without mutating shared registered schemas across concurrent or sequential sessions.
func TestListToolsProjectsCallerSchemas(t *testing.T) {
	t.Parallel()

	// Arrange one shared MCP server serving managed, delegated, and external sessions with full tool access.
	const proof = "managed-proof"
	mocks := gomock.NewController(t)
	usecase := NewMockUsecase(mocks)
	fullAccess := ToolAccess{
		MemoryScope: 0,
		WaitPolicy:  delegation.WaitPolicy{},
		Subagents:   true,
		Workflows:   true,
		Init:        true,
	}
	usecase.EXPECT().ToolAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, session mo.Option[string], binding mo.Option[delegation.ManagedBinding]) (ToolAccess, error) {
			access := fullAccess
			switch {
			case binding.IsSome():
				access.MemoryScope = memory.ScopeAll
			case session.OrEmpty() == "sf-2":
				access.MemoryScope = memory.ScopeWorkspace
				access.Subagents = false
			case session.IsSome():
				access.MemoryScope = memory.ScopeCurrent
			}
			return access, nil
		},
	).
		AnyTimes()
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

	// Act by listing tools for managed first, delegated second, and external third on the same server.
	managedHeaders := initManagedTestMCPSession(t, ctx, server, proof)
	managedTools := fetchListedTools(t, ctx, server, managedHeaders)

	delegatedHeaders := initTestMCPSession(t, ctx, server, mo.Some("sf-1"), false)
	delegatedTools := fetchListedTools(t, ctx, server, delegatedHeaders)

	externalHeaders := initTestMCPSession(t, ctx, server, mo.None[string](), false)
	externalTools := fetchListedTools(t, ctx, server, externalHeaders)

	workspaceHeaders := initTestMCPSession(t, ctx, server, mo.Some("sf-2"), false)
	workspaceTools := fetchListedTools(t, ctx, server, workspaceHeaders)

	// Assert memory tools have no token field and scope choices reflect the caller's grant.
	for _, name := range []string{toolMemoryRecall, toolMemoryGet, toolMemoryScan, toolMemorySessions, toolMemorySketch} {
		require.NotContains(t, externalTools, name)
		for _, granted := range []map[string]mcp.Tool{managedTools, delegatedTools} {
			require.Contains(t, granted, name)
			require.NotContains(t, listedProperties(t, granted[name]), argOrchestratorToken)
		}
	}
	for _, name := range []string{toolMemoryRecall, toolMemorySessions} {
		require.NotContains(t, listedProperties(t, delegatedTools[name]), argMemoryScope)
		declared := listedProperties(t, managedTools[name])[argMemoryScope]
		require.Equal(t, []any{"current", "workspace", "all"}, declared["enum"])
		limited := listedProperties(t, workspaceTools[name])[argMemoryScope]
		require.Equal(t, []any{"current", "workspace"}, limited["enum"])
	}
	recallProps := listedProperties(t, managedTools[toolMemoryRecall])
	recallBlockTypes := recallProps[argMemoryBlockTypes]
	require.Equal(t, "array", recallBlockTypes["type"])
	require.EqualValues(t, 1, recallBlockTypes["minItems"])
	recallItems, ok := recallBlockTypes["items"].(map[string]any)
	require.True(t, ok)
	require.ElementsMatch(t, []any{"conversation", "thinking", "tool_call", "tool_output"}, recallItems["enum"])
	getBlockType := listedProperties(t, managedTools[toolMemoryGet])[argMemoryBlockType]
	require.ElementsMatch(t, []any{"all", "conversation", "thinking", "tool_call", "tool_output"}, getBlockType["enum"])

	// Assert the public schemas use the current names and match the executable result and character bounds.
	for _, granted := range []map[string]mcp.Tool{managedTools, workspaceTools} {
		assertListedToolSchema(
			t,
			granted,
			toolMemoryRecall,
			[]string{
				"block_types",
				"exclude_current",
				"limit",
				"query",
				"scope",
				"since",
				"subagent",
				"target_id",
				"until",
			},
			[]string{"query"},
		)
		exclude := listedProperties(t, granted[toolMemoryRecall])["exclude_current"]
		require.Equal(t, "boolean", exclude["type"])
		require.Equal(t, false, exclude["default"])
	}
	assertListedToolSchema(t, delegatedTools, toolMemoryRecall,
		[]string{"block_types", "limit", "query", "since", "subagent", "target_id", "until"}, []string{"query"})
	assertListedToolSchema(t, managedTools, toolMemorySessions,
		[]string{"include_archived", "limit", "offset", "scope", "since", "until"}, nil)
	assertListedToolSchema(t, workspaceTools, toolMemorySketch, []string{"max_chars", "target_id"}, nil)
	assertListedToolSchema(t, managedTools, toolMemoryScan,
		[]string{"block_type", "from", "limit", "offset", "query", "target_id", "to"}, []string{"query"})
	scan := listedProperties(t, managedTools[toolMemoryScan])
	require.Equal(t, getBlockType["enum"], scan["block_type"]["enum"])
	require.Equal(t, "all", scan["block_type"]["default"])
	require.EqualValues(t, 0, scan["offset"]["minimum"])
	require.EqualValues(t, 0, scan["offset"]["default"])
	require.EqualValues(t, 1, scan["from"]["minimum"])
	require.EqualValues(t, 1, scan["to"]["minimum"])
	assertListedToolSchema(t, managedTools, toolMemoryGet,
		[]string{"block_type", "cursor", "from", "max_chars", "tail", "target_id", "to"}, nil)
	for _, bound := range []struct {
		tool, argument         string
		defaultValue, maxValue int
	}{
		{tool: toolMemoryRecall, argument: argMemoryLimit, defaultValue: 5, maxValue: 10},
		{tool: toolMemorySessions, argument: argMemoryLimit, defaultValue: 10, maxValue: 20},
		{tool: toolMemoryScan, argument: argMemoryLimit, defaultValue: 10, maxValue: 20},
		{tool: toolMemorySketch, argument: argMemoryMaxChars, defaultValue: 4000, maxValue: 10000},
		{tool: toolMemoryGet, argument: argMemoryMaxChars, defaultValue: 8000, maxValue: 16000},
	} {
		property := listedProperties(t, managedTools[bound.tool])[bound.argument]
		require.EqualValues(t, 1, property["minimum"])
		require.EqualValues(t, bound.maxValue, property["maximum"])
		require.EqualValues(t, bound.defaultValue, property["default"])
	}

	// Arrange a scope argument that is invalid for every caller.
	const malformed = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":` +
		`{"name":"memory_recall","arguments":{"query":"test","scope":"not-a-scope"}}}`
	for _, headers := range []http.Header{externalHeaders, delegatedHeaders, workspaceHeaders} {
		// Act by submitting the malformed scope through each caller connection.
		status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, malformed)
		// Assert the error does not disclose hidden selectors, wider choices, or the supplied value.
		require.Equal(t, http.StatusOK, status)
		var reply struct {
			Result mcp.CallToolResult `json:"result"`
		}
		require.NoError(t, json.Unmarshal(body, &reply))
		require.True(t, reply.Result.IsError)
		text, ok := reply.Result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		require.NotContains(t, text.Text, `"all"`)
		require.NotContains(t, text.Text, "not-a-scope")
		if headers.Get(mcpwire.DelegatedSessionHeader) != "sf-2" {
			require.NotContains(t, text.Text, `"scope"`)
		}
	}

	// Act by submitting a malformed hidden selector to a current-only caller.
	const hidden = `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":` +
		`{"name":"memory_recall","arguments":{"query":"test","exclude_current":"not-a-boolean"}}}`
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, delegatedHeaders, hidden)
	// Assert the diagnostic identifies only visible arguments.
	require.Equal(t, http.StatusOK, status)
	var hiddenReply struct {
		Result mcp.CallToolResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &hiddenReply))
	require.True(t, hiddenReply.Result.IsError)
	diagnostic, ok := hiddenReply.Result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.NotContains(t, diagnostic.Text, "exclude_current")
	require.NotContains(t, diagnostic.Text, "not-a-boolean")
	require.Contains(t, diagnostic.Text, "target_id")

	// Arrange fractional, wrong-typed, and explicit null optional memory arguments.
	for _, tc := range []struct {
		payload, argument, expectedType, actualType string
	}{
		{
			payload: `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":` +
				`{"name":"memory_get","arguments":{"tail":1.5}}}`,
			argument: "tail", expectedType: "integer", actualType: "number",
		},
		{
			payload: `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":` +
				`{"name":"memory_get","arguments":{"to":"bad"}}}`,
			argument: "to", expectedType: "integer", actualType: "string",
		},
		{
			payload: `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":` +
				`{"name":"memory_get","arguments":{"from":null,"tail":1}}}`,
			argument: "from", expectedType: "integer", actualType: "null",
		},
		{
			payload: `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":` +
				`{"name":"memory_recall","arguments":{"query":"x","subagent":null}}}`,
			argument: "subagent", expectedType: "string", actualType: "null",
		},
	} {
		// Act by calling the tool through the real MCP SDK.
		status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, managedHeaders, tc.payload)
		// Assert a tool error names the offending argument and both types.
		require.Equal(t, http.StatusOK, status)
		var reply struct {
			Result mcp.CallToolResult `json:"result"`
		}
		require.NoError(t, json.Unmarshal(body, &reply))
		require.True(t, reply.Result.IsError)
		text, ok := reply.Result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		var toolErr struct {
			Error string `json:"error"`
		}
		require.NoError(t, json.Unmarshal([]byte(text.Text), &toolErr))
		require.Contains(t, toolErr.Error, strconv.Quote(tc.argument))
		require.Contains(t, toolErr.Error, tc.expectedType)
		require.Contains(t, toolErr.Error, tc.actualType)
	}

	// Assert managed callers omit cwd from init, workflow_activate, and workflow_find, and require orchestrator_token.
	assertListedToolSchema(t, managedTools, toolInit, nil, nil)
	assertListedToolSchema(
		t,
		managedTools,
		toolActivate,
		[]string{"description", "orchestrator_token", "revision", "run_id", "workflow_id"},
		[]string{"orchestrator_token", "workflow_id"},
	)
	assertListedToolSchema(
		t,
		managedTools,
		toolFind,
		[]string{"orchestrator_token"},
		[]string{"orchestrator_token"},
	)
	assertListedToolSchema(
		t,
		managedTools,
		toolInspect,
		[]string{"orchestrator_token", "run_id"},
		[]string{"orchestrator_token", "run_id"},
	)
	assertListedToolSchema(
		t,
		managedTools,
		toolTransition,
		[]string{"basis", "ground", "orchestrator_token", "revision", "run_id", "to"},
		[]string{"orchestrator_token", "run_id", "revision", "to", "basis"},
	)
	assertListedToolSchema(
		t,
		managedTools,
		toolExit,
		[]string{"orchestrator_token", "reason", "revision", "run_id"},
		[]string{"orchestrator_token", "run_id", "revision", "reason"},
	)

	// Assert delegated callers omit cwd from init and omit orchestrator_token and cwd from workflow tools.
	assertListedToolSchema(t, delegatedTools, toolInit, nil, nil)
	assertListedToolSchema(
		t,
		delegatedTools,
		toolActivate,
		[]string{"description", "revision", "run_id", "workflow_id"},
		[]string{"workflow_id"},
	)
	assertListedToolSchema(t, delegatedTools, toolFind, nil, nil)
	assertListedToolSchema(t, delegatedTools, toolInspect, []string{"run_id"}, []string{"run_id"})
	assertListedToolSchema(
		t,
		delegatedTools,
		toolTransition,
		[]string{"basis", "ground", "revision", "run_id", "to"},
		[]string{"run_id", "revision", "to", "basis"},
	)
	assertListedToolSchema(
		t,
		delegatedTools,
		toolExit,
		[]string{"reason", "revision", "run_id"},
		[]string{"run_id", "revision", "reason"},
	)

	// Assert external callers still receive cwd and required orchestrator_token after earlier projections.
	assertListedToolSchema(t, externalTools, toolInit, []string{"cwd"}, nil)
	assertListedToolSchema(
		t,
		externalTools,
		toolActivate,
		[]string{"cwd", "description", "orchestrator_token", "revision", "run_id", "workflow_id"},
		[]string{"orchestrator_token", "workflow_id"},
	)
	assertListedToolSchema(
		t,
		externalTools,
		toolFind,
		[]string{"cwd", "orchestrator_token"},
		[]string{"orchestrator_token"},
	)
	assertListedToolSchema(
		t,
		externalTools,
		toolInspect,
		[]string{"orchestrator_token", "run_id"},
		[]string{"orchestrator_token", "run_id"},
	)
	assertListedToolSchema(
		t,
		externalTools,
		toolTransition,
		[]string{"basis", "ground", "orchestrator_token", "revision", "run_id", "to"},
		[]string{"orchestrator_token", "run_id", "revision", "to", "basis"},
	)
	assertListedToolSchema(
		t,
		externalTools,
		toolExit,
		[]string{"orchestrator_token", "reason", "revision", "run_id"},
		[]string{"orchestrator_token", "run_id", "revision", "reason"},
	)
}

// listedProperties decodes only property schemas, without asserting description wording.
func listedProperties(t *testing.T, tool mcp.Tool) map[string]map[string]any {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	require.NoError(t, err)
	var input struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &input))
	return input.Properties
}

// initManagedTestMCPSession opens an initialized MCP session authenticated with a managed bridge proof.
func initManagedTestMCPSession(
	t *testing.T,
	ctx context.Context,
	server *httptest.Server,
	proof string,
) http.Header {
	t.Helper()
	headers := make(http.Header)
	headers.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	headers.Set(mcpwire.ManagedProofHeader, proof)
	const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
		`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	status, reply, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, handshake)
	require.Equal(t, http.StatusOK, status, "%s", body)
	headers.Set(sessionHeader, reply.Get(sessionHeader))
	const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, initialized)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	return headers
}

// fetchListedTools requests tools/list on an initialized session and indexes tools by name.
func fetchListedTools(
	t *testing.T,
	ctx context.Context,
	server *httptest.Server,
	headers http.Header,
) map[string]mcp.Tool {
	t.Helper()
	const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, listTools)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &listed), "%s", body)
	out := make(map[string]mcp.Tool, len(listed.Result.Tools))
	for i := range listed.Result.Tools {
		tool := listed.Result.Tools[i]
		out[tool.Name] = tool
	}
	return out
}

// assertListedToolSchema verifies property keys and required fields of one advertised tool schema.
func assertListedToolSchema(
	t *testing.T,
	tools map[string]mcp.Tool,
	name string,
	wantKeys, wantRequired []string,
) {
	t.Helper()
	tool, ok := tools[name]
	require.True(t, ok, "missing tool %s", name)
	raw, err := json.Marshal(tool.InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema), "%s", raw)
	require.Equal(t, wantKeys, slices.Sorted(maps.Keys(schema.Properties)), "properties for %s", name)
	require.Equal(t, wantRequired, schema.Required, "required for %s", name)
}

//go:build integration

package mcp

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestFilteredPromptPages verifies that invisible IDs cannot consume a page or leak into previews.
func TestFilteredPromptPages(t *testing.T) {
	t.Parallel()
	// Arrange two full pages and one last grant, interleaved with hidden IDs.
	defs := make(map[string]workflow.Definition)
	names := make(map[string]struct{})
	const (
		granted  = 2*promptPageSize + 1
		count    = 2 * granted
		idFormat = "%0*d"
	)
	width := len(fmt.Sprint(count - 1))
	want := make([]string, 0, granted)
	for i := range count {
		id := fmt.Sprintf(idFormat, width, i)
		var definition workflow.Definition
		definition.ID = id
		defs[id] = definition
		if i%2 == 1 {
			names[id] = struct{}{}
			want = append(want, id)
		}
	}
	var agent config.Agent
	agent.Workflows.Names = names
	catalog := config.WorkflowCatalog{
		Definitions:  defs,
		Orchestrator: config.Permissions{},
		Agents:       map[string]config.Agent{"reader": agent},
	}
	boundID := mo.Some("sf-1")
	permitted := catalog.List("reader")

	mocks := gomock.NewController(t)
	usecase := NewMockUsecase(mocks)
	usecase.EXPECT().ListWorkflows(gomock.Any(), boundID).Return(permitted, nil)
	usecase.EXPECT().ListWorkflowPreviews(gomock.Any(), boundID).Return(permitted, nil).AnyTimes()
	usecase.EXPECT().GetWorkflowPreview(gomock.Any(), boundID, fmt.Sprintf(idFormat, width, 2)).
		Return(mo.None[WorkflowPreview](), nil)
	usecase.EXPECT().GetWorkflowPreview(gomock.Any(), boundID, fmt.Sprintf(idFormat, width, 1)).
		Return(mo.Some(WorkflowPreview{
			Definition: defs[fmt.Sprintf(idFormat, width, 1)],
			Delegated:  true,
		}), nil)

	service := New(usecase, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	headers := initTestMCPSession(t, ctx, server, boundID, false)

	// Act and assert: workflow_list offers exactly the same ordered names as the permitted preview set.
	const listWorkflowsCall = `{"jsonrpc":"2.0","id":2,"method":"tools/call",` +
		`"params":{"name":"workflow_list","arguments":{}}}`
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, listWorkflowsCall)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listReply struct {
		Result struct {
			IsError           bool               `json:"isError"`
			StructuredContent workflowListOutput `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &listReply))
	require.False(t, listReply.Result.IsError)
	require.Len(t, listReply.Result.StructuredContent.Workflows, granted)
	for i, item := range listReply.Result.StructuredContent.Workflows {
		require.Equal(t, want[i], item.ID)
	}

	var cursor string
	reqID := 3
	for len(want) > 0 {
		// Act by listing the first page or following the previous cursor.
		var payload string
		if cursor == "" {
			payload = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"prompts/list","params":{}}`, reqID)
		} else {
			payload = fmt.Sprintf(
				`{"jsonrpc":"2.0","id":%d,"method":"prompts/list","params":{"cursor":%q}}`,
				reqID,
				cursor,
			)
		}
		reqID++
		status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, payload)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var pageReply struct {
			Result mcp.ListPromptsResult `json:"result"`
		}
		require.NoError(t, json.Unmarshal(body, &pageReply))

		// Assert each page contains the next permitted IDs in order.
		size := min(promptPageSize, len(want))
		require.Len(t, pageReply.Result.Prompts, size)
		for i, prompt := range pageReply.Result.Prompts {
			require.Equal(t, want[i], prompt.Name)
		}
		want = want[size:]
		// Assert the cursor ends exactly when the grants run out.
		if len(want) == 0 {
			require.Empty(t, pageReply.Result.NextCursor)
		} else {
			require.NotEmpty(t, pageReply.Result.NextCursor)
			cursor = pageReply.Result.NextCursor
		}
	}

	// Act with a malformed cursor, an existing but ungranted ID, and a granted ID with unexpected arguments.
	var errReply struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers,
		`{"jsonrpc":"2.0","id":90,"method":"prompts/list","params":{"cursor":"!"}}`)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(body, &errReply))
	require.NotNil(t, errReply.Error)

	errReply.Error = nil
	status, _, body = sendMCPRequest(
		t,
		ctx,
		server,
		http.MethodPost,
		headers,
		fmt.Sprintf(
			`{"jsonrpc":"2.0","id":91,"method":"prompts/get","params":{"name":%q}}`,
			fmt.Sprintf(idFormat, width, 2),
		),
	)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(body, &errReply))
	require.NotNil(t, errReply.Error)

	errReply.Error = nil
	status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers,
		fmt.Sprintf(
			`{"jsonrpc":"2.0","id":92,"method":"prompts/get","params":{"name":%q,"arguments":{"agent":"other"}}}`,
			fmt.Sprintf(idFormat, width, 1),
		))
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(body, &errReply))
	require.NotNil(t, errReply.Error)
}

// TestManagedPromptPreview verifies prompts/get succeeds on an authenticated managed chat session.
func TestManagedPromptPreview(t *testing.T) {
	t.Parallel()

	// Arrange a managed principal with one permitted workflow preview.
	const proof = "managed-prompt-proof"
	var def workflow.Definition
	def.ID = "review"
	def.Description = "Review changes"
	mocks := gomock.NewController(t)
	usecase := NewMockUsecase(mocks)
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
	usecase.EXPECT().GetWorkflowPreview(gomock.Any(), mo.None[string](), "review").Return(
		mo.Some(WorkflowPreview{
			Definition: def,
			Delegated:  false,
		}),
		nil,
	)

	service := New(usecase, "v0.2.0")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	headers := initManagedTestMCPSession(t, ctx, server, proof)

	// Act by requesting the workflow preview through prompts/get.
	const call = `{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"review"}}`
	status, _, body := sendMCPRequest(t, ctx, server, http.MethodPost, headers, call)

	// Assert prompts/get returns the workflow description and one user message.
	require.Equal(t, http.StatusOK, status, "%s", body)
	var reply struct {
		Result mcp.GetPromptResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &reply))
	require.Equal(t, def.Description, reply.Result.Description)
	require.Len(t, reply.Result.Messages, 1)
}

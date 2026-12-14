//go:build integration

package mcp

import (
	"context"
	"fmt"
	"testing"

	"github.com/samber/mo"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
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
	var actor session.Identity
	actor.Agent = "reader"
	actor.SessionID = mo.Some("sf-1")
	// Act and assert: workflow_list offers exactly the same ordered names as the permitted preview set.
	ctx := context.WithValue(t.Context(), catalogKey{}, catalog)
	list, listErr := new(Service).listWorkflows(ctx, actor, struct{}{})
	require.NoError(t, listErr)
	require.Len(t, list.Workflows, granted)
	for i, item := range list.Workflows {
		require.Equal(t, want[i], item.ID)
	}
	var params *mcp.ListPromptsParams
	for len(want) > 0 {
		// Act by listing the first page or following the previous cursor.
		page, err := listPrompts(ctx, catalog, actor, params)
		// Assert each page contains the next permitted IDs in order.
		require.NoError(t, err)
		size := min(promptPageSize, len(want))
		require.Len(t, page.Prompts, size)
		for i, prompt := range page.Prompts {
			require.Equal(t, want[i], prompt.Name)
		}
		want = want[size:]
		// Assert the cursor ends exactly when the grants run out.
		if len(want) == 0 {
			require.Empty(t, page.NextCursor)
		} else {
			require.NotEmpty(t, page.NextCursor)
			params = &mcp.ListPromptsParams{Meta: nil, Cursor: page.NextCursor}
		}
	}

	// Act with a malformed cursor and an existing but ungranted ID.
	_, invalid := listPrompts(ctx, catalog, actor, &mcp.ListPromptsParams{Meta: nil, Cursor: "!"})
	//nolint:exhaustruct_v5 // The SDK defaults prompt arguments and metadata.
	_, denied := getPrompt(catalog, actor, &mcp.GetPromptParams{Name: fmt.Sprintf(idFormat, width, 2)})
	// Act with a granted ID but unexpected arguments.
	_, extra := getPrompt(
		catalog,
		actor,
		&mcp.GetPromptParams{
			Meta:           nil,
			Name:           fmt.Sprintf(idFormat, width, 1),
			Arguments:      map[string]string{"agent": "other"},
			InputResponses: nil,
			RequestState:   "",
		},
	)
	// Assert each request fails.
	require.Error(t, extra)
	require.Error(t, invalid)
	require.Error(t, denied)
}

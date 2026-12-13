//go:build integration

package mcp

import (
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestFilteredPromptPages verifies that invisible IDs cannot consume a page or leak into previews.
func TestFilteredPromptPages(t *testing.T) {
	t.Parallel()
	// Arrange an interleaved catalog with more permitted definitions than fit on one page.
	defs := make(map[string]workflow.Definition)
	names := make(map[string]struct{})
	for i := range 250 {
		id := fmt.Sprintf("%03d", i)
		var definition workflow.Definition
		definition.ID = id
		defs[id] = definition
		if i%2 == 1 {
			names[id] = struct{}{}
		}
	}
	var agent config.Agent
	agent.Type = config.Main
	agent.Workflows.Names = names
	catalog := config.WorkflowCatalog{
		Definitions: defs,
		Agents:      map[string]config.Agent{"reader": agent},
	}
	reg := session.Registration{
		Name:      "reader",
		Delegated: false,
	}
	// Act by listing the first page under this registration.
	first, err := listPrompts(catalog, reg, nil)
	// Assert every result fits the filtered and ordered view.
	require.NoError(t, err)
	require.Len(t, first.Prompts, 100)
	require.Equal(t, "001", first.Prompts[0].Name)
	require.Equal(t, "199", first.Prompts[99].Name)
	require.NotEmpty(t, first.NextCursor)
	// Act on the next page, a bad cursor and a disallowed preview.
	second, err := listPrompts(catalog, reg, &mcp.ListPromptsParams{Meta: nil, Cursor: first.NextCursor})
	_, invalid := listPrompts(catalog, reg, &mcp.ListPromptsParams{Meta: nil, Cursor: "!"})
	//nolint:exhaustruct_v5 // The SDK defaults prompt arguments and metadata.
	_, denied := getPrompt(catalog, reg, &mcp.GetPromptParams{Name: "002"})
	// Assert the remaining authorized results and protocol errors.
	require.NoError(t, err)
	require.Len(t, second.Prompts, 25)
	require.Equal(t, "201", second.Prompts[0].Name)
	require.Empty(t, second.NextCursor)
	require.Error(t, invalid)
	require.Error(t, denied)
}

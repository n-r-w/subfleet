//go:build integration

package mcp

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Prompt exercises one page or one preview and preserves a protocol refusal for comparison.
func (h *Clients) Prompt(ctx context.Context, in struct {
	Client  string   `json:"client"`
	Name    string   `json:"name"`
	Cursor  string   `json:"cursor"`
	Private []string `json:"private"`
},
) (any, error) {
	session := h.clients[in.Client]
	if session == nil {
		return nil, fmt.Errorf("unknown MCP client %q", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	if in.Name == "" {
		result, err := session.ListPrompts(limit, &mcp.ListPromptsParams{Meta: nil, Cursor: in.Cursor})
		if err != nil {
			return map[string]string{"error": err.Error()}, checkDisclosure(err.Error(), in.Private)
		}
		if result.NextCursor != "" {
			return result, nil
		}
		prompts := result.Prompts
		// An empty menu is an array, even when the SDK returns a nil slice.
		if prompts == nil {
			prompts = []*mcp.Prompt{}
		}
		return map[string]any{"prompts": prompts}, nil
	}
	//nolint:exhaustruct_v5 // The SDK defaults optional request metadata and arguments.
	result, err := session.GetPrompt(limit, &mcp.GetPromptParams{Name: in.Name})
	if err != nil {
		return map[string]string{"error": err.Error()}, checkDisclosure(err.Error(), in.Private)
	}
	return result, nil
}

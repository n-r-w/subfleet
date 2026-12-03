package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// toolListSubagents names the caller-scoped discovery tool.
	toolListSubagents = "list_subagents"
	// discoveryDescription describes the credential and role filtering.
	discoveryDescription = "List available subagents permitted for this connection. Use the bearer token returned by init."
)

// discoveryInput carries the orchestrator's credential.
type discoveryInput struct {
	Token string `json:"orchestrator_token" jsonschema:"Bearer token returned by init"`
}

// discoveryOutput contains only permitted and available roles.
type discoveryOutput struct {
	Subagents []subagentOutput `json:"subagents"`
}

// subagentOutput describes an available configured role.
type subagentOutput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// registerDiscovery adds caller-scoped discovery to the stateful MCP server.
func (s *Service) registerDiscovery() {
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	mcp.AddTool(s.server, &mcp.Tool{Name: toolListSubagents, Description: discoveryDescription}, s.discover)
}

// discover verifies the persisted credential before applying the immutable connection's caller.
func (s *Service) discover(
	ctx context.Context,
	req *mcp.CallToolRequest,
	input discoveryInput,
) (*mcp.CallToolResult, discoveryOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return discoveryFailure(err)
	}
	defer release()
	if verifyErr := s.delegation.VerifyOrchestrator(ctx, input.Token); verifyErr != nil {
		return discoveryFailure(verifyErr)
	}
	bound := ctx.Value(connectionKey{}).(connection)
	agents, err := s.catalog.ListSubagents(ctx, bound.caller)
	if err != nil {
		return discoveryFailure(err)
	}
	output := discoveryOutput{Subagents: make([]subagentOutput, 0, len(agents))}
	for _, agent := range agents {
		output.Subagents = append(output.Subagents, subagentOutput(agent))
	}
	return nil, output, nil
}

// discoveryFailure preserves the handler error without returning catalog data.
func discoveryFailure(err error) (*mcp.CallToolResult, discoveryOutput, error) {
	const errorField = "error"
	var result mcp.CallToolResult
	result.StructuredContent = map[string]string{errorField: err.Error()}
	result.SetError(err)
	return &result, discoveryOutput{}, nil
}

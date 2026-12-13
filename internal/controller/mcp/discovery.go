package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// toolListSubagents names the agent-scoped discovery tool.
	toolListSubagents = "subagent_list"
	// discoveryDescription describes the credential and role filtering.
	discoveryDescription = "List the subagents you can start and what each one does."
)

// discoveryInput carries the orchestrator's credential.
type discoveryInput struct {
	initInput
	Token string `json:"orchestrator_token" jsonschema:"Bearer returned by subagent_init."`
}

// credentials combines the two independent bearer arguments.
func (in discoveryInput) credentials(ctx context.Context) Credentials {
	return Credentials{
		Access: in.access(ctx),
		Token:  in.Token,
	}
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

// registerDiscovery adds agent-scoped discovery to the stateful MCP server.
func (s *Service) registerDiscovery() {
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	addTool(s, &mcp.Tool{Name: toolListSubagents, Description: discoveryDescription}, s.discover)
}

// discover verifies the persisted credential before applying the acting agent's grants.
func (s *Service) discover(
	ctx context.Context,
	req *mcp.CallToolRequest,
	input discoveryInput,
) (discoveryOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return discoveryOutput{}, err
	}
	defer release()
	actor, err := s.delegation.VerifyOrchestrator(ctx, input.credentials(ctx))
	if err != nil {
		return discoveryOutput{}, err
	}
	agents, err := s.catalog.ListSubagents(ctx, actor)
	if err != nil {
		return discoveryOutput{}, err
	}
	output := discoveryOutput{Subagents: make([]subagentOutput, 0, len(agents))}
	for _, agent := range agents {
		output.Subagents = append(output.Subagents, subagentOutput(agent))
	}
	return output, nil
}

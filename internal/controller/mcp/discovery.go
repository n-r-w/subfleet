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
	// Token is the orchestrator token identifying the caller's session scope.
	Token string `json:"orchestrator_token" jsonschema:"Orchestrator token from init or session context."`
}

// credentials pairs the owner token with the admitted bridge context.
func (in discoveryInput) credentials(ctx context.Context) Caller {
	return caller(ctx, in.Token)
}

// discoveryOutput contains only permitted and available roles.
type discoveryOutput struct {
	// Subagents lists the roles visible to the caller.
	Subagents []subagentOutput `json:"subagents"`
}

// subagentOutput describes an available configured role.
type subagentOutput struct {
	// Name is the identifier accepted by subagent_start.
	Name string `json:"name"`
	// Description summarizes the role's purpose for the caller.
	Description string `json:"description"`
}

// RefreshTools republishes catalog discovery on startup and successful reload.
// On our 2025 protocols the SDK sends list_changed on registration, whereas
// ServerSession.NotifyToolListChanged requires a 2026 subscriptions stream.
func (s *Service) RefreshTools() {
	//nolint:exhaustruct_v5 // Registration supplies the input schema; the SDK defaults output and metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolListSubagents,
			Description: discoveryDescription,
			Annotations: readOnlyAnnotations(),
		},
		s.discover,
	)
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
	agents, err := s.usecase.ListSubagents(ctx, input.credentials(ctx))
	if err != nil {
		return discoveryOutput{}, err
	}
	return discoveryOutput{Subagents: toSubagentOutputs(agents)}, nil
}

// toSubagentOutputs converts discovered roles into the public MCP slice, always non-nil.
func toSubagentOutputs(agents []Subagent) []subagentOutput {
	out := make([]subagentOutput, 0, len(agents))
	for _, agent := range agents {
		out = append(out, subagentOutput(agent))
	}
	return out
}

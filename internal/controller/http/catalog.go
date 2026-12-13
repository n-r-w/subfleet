package http

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
)

// GetHealth reports daemon reachability and availability of every installation.
func (s *Service) GetHealth(
	ctx context.Context,
	_ operator.GetHealthRequestObject,
) (operator.GetHealthResponseObject, error) {
	statuses := s.catalog.CheckBackends(ctx)
	if err := ctx.Err(); err != nil {
		//nolint:nilerr // A typed error response is not a handler failure.
		return operator.GetHealth500JSONResponse{Error: err.Error()}, nil
	}
	backends := make(map[string]operator.Availability, len(statuses))
	for name, status := range statuses {
		backends[name] = availabilityResponse(status)
	}
	return operator.GetHealth200JSONResponse{
		Ok:       true,
		Backends: backends,
	}, nil
}

// GetAgents lists configured roles, showing failures rather than hiding unavailable roles.
func (s *Service) GetAgents(
	ctx context.Context,
	_ operator.GetAgentsRequestObject,
) (operator.GetAgentsResponseObject, error) {
	view := s.catalog.ListAgents(ctx)
	if err := ctx.Err(); err != nil {
		//nolint:nilerr // A typed error response is not a handler failure.
		return operator.GetAgents500JSONResponse{Error: err.Error()}, nil
	}
	agents := make([]operator.Agent, 0, len(view))
	for index := range view {
		agents = append(agents, agentResponse(view[index]))
	}
	return operator.GetAgents200JSONResponse{
		Agents: agents,
	}, nil
}

// agentResponse projects one role and its prerequisite outcome to the wire contract.
func agentResponse(agent Agent) operator.Agent {
	var available *bool
	status := availabilityResponse(agent.Availability)
	if agent.Type.Delegatable() {
		available = &status.Available
	}
	return operator.Agent{
		Name:             agent.Name,
		Type:             operator.AgentType(agent.Type),
		Description:      mo.EmptyableToOption(agent.Description).ToPointer(),
		Backend:          mo.EmptyableToOption(agent.Backend).ToPointer(),
		Driver:           mo.EmptyableToOption(string(agent.Driver)).ToPointer(),
		Model:            mo.EmptyableToOption(agent.Model).ToPointer(),
		Tags:             append([]string{}, agent.Tags...),
		Available:        available,
		HandlerId:        status.HandlerId,
		InstalledVersion: status.InstalledVersion,
		Reason:           status.Reason,
		Warning:          status.Warning,
	}
}

// availabilityResponse preserves the complete prerequisite failure and any compatibility warning.
func availabilityResponse(status catalog.Availability) operator.Availability {
	var reason *string
	if status.Failure != nil {
		reason = new(status.Failure.Error())
	}
	return operator.Availability{
		Available:        status.Failure == nil,
		HandlerId:        mo.EmptyableToOption(status.HandlerID).ToPointer(),
		InstalledVersion: mo.EmptyableToOption(status.Version).ToPointer(),
		Reason:           reason,
		Warning:          mo.EmptyableToOption(status.Warning).ToPointer(),
	}
}

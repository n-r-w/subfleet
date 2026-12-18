package catalog

import (
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// SelectLaunch checks bound authorization and selects the role and backend from one snapshot.
func (s *Service) SelectLaunch(
	actor delegation.Identity,
	agent string,
) (executionuc.LaunchSettings, mo.Option[workflow.Definition], error) {
	initial := mo.None[workflow.Definition]()
	cfg := s.active.Load().cfg
	policy, err := grants(cfg, actor)
	if err != nil {
		return executionuc.LaunchSettings{}, initial, err
	}
	if !policy.Allows(agent) {
		return executionuc.LaunchSettings{}, initial, delegation.UnavailableRole.WithCause(
			fmt.Errorf("agent %q is not permitted to start subagent %q", actor.Agent, agent),
		)
	}
	role, ok := cfg.Agents[agent]
	if !ok {
		return executionuc.LaunchSettings{}, initial, delegation.UnavailableRole.WithCause(
			fmt.Errorf("subagent %q is not configured", agent),
		)
	}
	if actor.Depth >= cfg.MaxDepth {
		return executionuc.LaunchSettings{}, initial, delegation.DelegationDepthExceeded.WithCause(
			fmt.Errorf("maximum delegation depth %d reached (acting agent depth %d)", cfg.MaxDepth, actor.Depth),
		)
	}
	if id, assigned := role.InitialWorkflow.Get(); assigned {
		initial = mo.Some(cfg.Workflows[id])
	}
	ttl := role.IdleTTLSeconds
	if ttl == 0 {
		ttl = cfg.IdleTTLSeconds
	}
	backend := cfg.Backends[role.Backend]
	return executionuc.LaunchSettings{
		Initiator:      actor.Agent,
		Agent:          agent,
		Depth:          actor.Depth + 1,
		IdleTTLSeconds: ttl,
		Role:           role,
		Backend:        backend,
		ServerSettings: cfg.ServerDriverSettings[backend.Driver],
		ManagedAgent:   cfg.ManagedAgents[agent],
	}, initial, nil
}

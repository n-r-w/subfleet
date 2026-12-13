package catalog

import (
	"fmt"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// SelectLaunch checks bound authorization and selects the role and backend from one snapshot.
func (s *Service) SelectLaunch(actor state.Identity, agent string) (session.LaunchSettings, error) {
	cfg := s.active.Load()
	policy, err := grants(cfg, actor)
	if err != nil {
		return session.LaunchSettings{}, err
	}
	if !policy.Allows(agent) {
		return session.LaunchSettings{}, session.LaunchRoleUnavailable.WithCause(
			fmt.Errorf("agent %q is not permitted to start subagent %q", actor.Agent, agent),
		)
	}
	role, ok := cfg.Agents[agent]
	if !ok || !role.Type.Delegatable() {
		return session.LaunchSettings{}, session.LaunchRoleUnavailable.WithCause(
			fmt.Errorf("subagent %q is not configured", agent),
		)
	}
	if actor.Depth >= cfg.MaxDepth {
		return session.LaunchSettings{}, session.LaunchDepthExceeded.WithCause(
			fmt.Errorf("maximum delegation depth %d reached (acting agent depth %d)", cfg.MaxDepth, actor.Depth),
		)
	}
	ttl := role.IdleTTLSeconds
	if ttl == 0 {
		ttl = cfg.IdleTTLSeconds
	}
	backend := cfg.Backends[role.Backend]
	return session.LaunchSettings{
		Initiator:      actor.Agent,
		Agent:          agent,
		Depth:          actor.Depth + 1,
		IdleTTLSeconds: ttl,
		Role:           role,
		Backend:        backend,
		ServerSettings: cfg.ServerDriverSettings[backend.Driver],
		ManagedAgent:   cfg.ManagedAgents[agent],
	}, nil
}

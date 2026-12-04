package catalog

import (
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// SelectLaunch checks bound authorization and selects the role and backend from one snapshot.
func (s *Service) SelectLaunch(caller, agent string, depth uint64) (session.LaunchSettings, error) {
	cfg := s.active.Load()
	policy, ok := cfg.Callers.Policies[caller]
	if !ok {
		return session.LaunchSettings{}, fmt.Errorf("bound caller %q is no longer configured", caller)
	}
	if !policy.Allows(agent) {
		return session.LaunchSettings{}, session.LaunchRoleUnavailable.WithCause(
			fmt.Errorf("caller %q is not permitted to start subagent %q", caller, agent),
		)
	}
	role, ok := cfg.Agents[agent]
	if !ok {
		return session.LaunchSettings{}, session.LaunchRoleUnavailable.WithCause(
			fmt.Errorf("subagent %q is not configured", agent),
		)
	}
	if depth >= cfg.MaxDepth {
		return session.LaunchSettings{}, session.LaunchDepthExceeded.WithCause(
			fmt.Errorf("maximum delegation depth %d reached (caller depth %d)", cfg.MaxDepth, depth),
		)
	}
	ttl := role.IdleTTLSeconds
	if ttl == 0 {
		ttl = cfg.IdleTTLSeconds
	}
	backend := cfg.Backends[role.Backend]
	return session.LaunchSettings{
		Caller:         caller,
		Agent:          agent,
		Depth:          depth + 1,
		IdleTTLSeconds: ttl,
		Role:           role,
		Backend:        backend,
		ServerSettings: cfg.ServerDriverSettings[backend.Driver],
		ManagedAgent:   cfg.ManagedAgents[agent],
	}, nil
}

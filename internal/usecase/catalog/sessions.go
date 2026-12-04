package catalog

import "fmt"

// ResolveSessionCaller binds a new inspection and its visibility from one snapshot.
func (s *Service) ResolveSessionCaller(requested string) (caller string, all bool, err error) {
	callers := s.active.Load().Callers
	caller, err = resolveInitialCaller(callers, requested)
	if err != nil {
		return "", false, err
	}
	return caller, callers.Policies[caller].CanViewAllSessions, nil
}

// CanViewAllSessions looks up the bound caller's session visibility without falling back.
func (s *Service) CanViewAllSessions(boundCaller string) (bool, error) {
	caller, ok := s.active.Load().Callers.Policies[boundCaller]
	if !ok {
		return false, fmt.Errorf("bound caller %q is no longer configured", boundCaller)
	}
	return caller.CanViewAllSessions, nil
}

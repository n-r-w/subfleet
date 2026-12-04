package catalog

import "fmt"

// CanViewAllSessions looks up the bound caller's session visibility without falling back.
func (s *Service) CanViewAllSessions(boundCaller string) (bool, error) {
	caller, ok := s.config.Callers.Policies[boundCaller]
	if !ok {
		return false, fmt.Errorf("bound caller %q is no longer configured", boundCaller)
	}
	return caller.CanViewAllSessions, nil
}

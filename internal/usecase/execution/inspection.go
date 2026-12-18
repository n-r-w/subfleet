package execution

// Resident observes activity for monitoring only; it does not reserve the actor or authorize a write.
func (s *Service) Resident(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resident[sessionID] != nil
}

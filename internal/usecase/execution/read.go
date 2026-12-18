package execution

// Shutdown returns the channel closed when the session service begins shutting down.
func (s *Service) Shutdown() <-chan struct{} {
	return s.shutdown
}

// registrySnapshot tracks actor handoffs independently of live reader notifications.
func (s *Service) registrySnapshot() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registryChanged
}

// signalRegistryLocked invalidates cold reads on reservation completion or actor eviction.
func (s *Service) signalRegistryLocked() {
	close(s.registryChanged)
	s.registryChanged = make(chan struct{})
}

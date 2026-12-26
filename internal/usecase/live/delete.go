package live

// SubscribeDeletedTasks registers a wake and lossless pending batch for one connected tab.
func (s *Service) SubscribeDeletedTasks() (wake <-chan struct{}, take func() []string, release func()) {
	signal := make(chan struct{}, 1)
	s.mu.Lock()
	s.deleted[signal] = nil
	s.mu.Unlock()
	return signal, func() []string {
			s.mu.Lock()
			defer s.mu.Unlock()
			pending, registered := s.deleted[signal]
			if registered {
				s.deleted[signal] = nil
			}
			return pending
		}, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.deleted, signal)
		}
}

// ForgetTasks drops overlays for deleted roots and sessions and wakes live readers after commit.
func (s *Service) ForgetTasks(taskIDs, sessionIDs []string) {
	if len(taskIDs) == 0 && len(sessionIDs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ids := range [][]string{taskIDs, sessionIDs} {
		for _, id := range ids {
			delete(s.chatFaults, id)
			delete(s.background, id)
			delete(s.faults, id)
			delete(s.hints, id)
			s.signalHistoryLocked(id)
		}
	}
	if len(taskIDs) != 0 {
		for signal, pending := range s.deleted {
			s.deleted[signal] = append(pending, taskIDs...)
			select {
			case signal <- struct{}{}:
			default:
			}
		}
	}
	s.broadcastLocked()
}

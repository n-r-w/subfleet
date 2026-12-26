package live

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// backgroundSnapshot ties live progress to its handle and attempt.
type backgroundSnapshot struct {
	// epoch is the generation of the reporting handle.
	epoch int64
	// attempt is the active input within that generation.
	attempt int64
	// progress is the last authoritative report for that scope.
	progress chat.BackgroundProgress
}

// PublishBackgroundProgress records live work for one managed attempt.
func (s *Service) PublishBackgroundProgress(owner string, epoch, attemptID int64, progress chat.BackgroundProgress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := backgroundSnapshot{
		epoch:    epoch,
		attempt:  attemptID,
		progress: progress,
	}
	if current, ok := s.background[owner]; ok && (current == next || current.epoch > epoch ||
		current.epoch == epoch && current.attempt > attemptID) {
		return
	}
	s.background[owner] = next
	s.notifyTasksChangedLocked([]string{owner})
}

// ClearBackgroundProgress drops the live snapshot for a retiring scope.
func (s *Service) ClearBackgroundProgress(owner string, epoch int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.background[owner]; ok && current.epoch == epoch {
		delete(s.background, owner)
		s.notifyTasksChangedLocked([]string{owner})
	}
}

// BackgroundProgress reads the snapshot only for the specified active scope.
func (s *Service) BackgroundProgress(owner string, epoch, attemptID int64) mo.Option[chat.BackgroundProgress] {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.background[owner]
	return mo.TupleToOption(current.progress, ok && current.epoch == epoch && current.attempt == attemptID)
}

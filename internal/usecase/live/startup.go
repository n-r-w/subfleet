package live

import (
	"strings"

	"github.com/samber/mo"
)

// startupSnapshot ties ephemeral startup status text to its managed handle generation.
type startupSnapshot struct {
	// epoch is the generation of the reporting handle.
	epoch int64
	// status is the latest human-readable startup progress text for that handle.
	status string
}

// PublishStartupStatus records ephemeral startup progress for one managed handle epoch.
func (s *Service) PublishStartupStatus(owner string, epoch int64, status string) {
	trimmed := strings.TrimSpace(status)
	if trimmed == "" {
		s.ClearStartupStatus(owner, epoch)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := startupSnapshot{
		epoch:  epoch,
		status: trimmed,
	}
	if current, ok := s.startup[owner]; ok && (current == next || current.epoch > epoch) {
		return
	}
	s.startup[owner] = next
	s.notifyTasksChangedLocked([]string{owner})
}

// ClearStartupStatus removes ephemeral startup progress for a retiring handle epoch.
func (s *Service) ClearStartupStatus(owner string, epoch int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.startup[owner]; ok && current.epoch == epoch {
		delete(s.startup, owner)
		s.notifyTasksChangedLocked([]string{owner})
	}
}

// StartupStatus reads ephemeral startup progress only for the specified handle epoch.
func (s *Service) StartupStatus(owner string, epoch int64) mo.Option[string] {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.startup[owner]
	return mo.TupleToOption(current.status, ok && current.epoch == epoch && current.status != "")
}

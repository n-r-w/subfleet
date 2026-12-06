package tmux

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// Prune removes only unchanged files installed by this daemon and no longer selected by any launch.
func (s *Service) Prune(ctx context.Context, cfg config.Config, retained []driver.AgentReference) error {
	if s.installed.Empty() {
		return nil
	}
	paths, err := s.referencedPaths(cfg, retained)
	if err != nil {
		return err
	}
	return s.installed.Prune(ctx, paths)
}

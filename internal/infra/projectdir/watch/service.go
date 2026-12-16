// Package watch adapts the local project-directory resolver for the CLI watch use case.
package watch

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

// Service resolves working directories and Git repositories for watch scope discovery.
type Service struct {
	dirs *projectdir.Service
}

var _ watchuc.ScopeResolver = (*Service)(nil)

// New constructs the watch scope-resolver adapter.
func New() *Service {
	return &Service{dirs: projectdir.New()}
}

// ResolveScope resolves the physical working directory and optional Git common directory for cwd.
func (s *Service) ResolveScope(ctx context.Context, cwd string) (watchuc.Scope, error) {
	physical, err := s.dirs.ResolveWorkingDirectory(cwd)
	if err != nil {
		return watchuc.Scope{}, fmt.Errorf("resolve watch directory: %w", err)
	}
	gitCommonDir, err := s.dirs.ResolveGitCommonDir(ctx, physical)
	if err != nil {
		return watchuc.Scope{}, err
	}
	return watchuc.Scope{
		PhysicalCWD:  physical,
		GitCommonDir: gitCommonDir,
	}, nil
}

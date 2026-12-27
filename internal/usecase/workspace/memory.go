package workspace

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// ResolveMemoryProject resolves a project for memory settings without requiring a live directory.
func (s *Service) ResolveMemoryProject(ctx context.Context, key string) (workspace.Project, error) {
	project, err := s.repo.GetProject(ctx, key)
	if !errors.Is(err, workspace.ErrProjectNotFound) {
		return project, err
	}
	origin, err := s.repo.FindHistoricalProjectOrigin(ctx, key)
	if err != nil {
		return workspace.Project{}, err
	}
	identity := projectid.Identity(origin.GitCommonDir, origin.PhysicalCWD)
	if identity.Path == origin.GitCommonDir {
		// With separate Git metadata, the recorded checkout is a better fallback than the metadata directory.
		if path := historicalCheckoutPath([]NavigationOrigin{origin}, origin.GitCommonDir); path != "" {
			identity.Path, identity.Name = path, filepath.Base(path)
		}
	}
	return s.newProject(origin.GitCommonDir, identity.Path, identity.Name), nil
}

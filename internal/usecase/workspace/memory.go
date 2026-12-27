package workspace

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// UpdateProjectMemory persists exclusion for a registered or historical project.
func (s *Service) UpdateProjectMemory(
	ctx context.Context,
	projectKey string,
	excluded bool,
) (web.ProjectMemoryReceipt, error) {
	project, err := s.ResolveMemoryProject(ctx, projectKey)
	if err != nil {
		return web.ProjectMemoryReceipt{}, err
	}
	project, err = s.repo.UpdateMemoryExclusion(ctx, project, excluded)
	if err != nil {
		return web.ProjectMemoryReceipt{}, err
	}
	postCommit := context.WithoutCancel(ctx)
	var queued bool
	if excluded {
		s.memory.PurgeProject(postCommit, project.Key)
	} else {
		queued = s.memory.EnqueueProject(postCommit, project.Key)
	}
	s.live.NotifyWorkspaceChanged()
	return web.ProjectMemoryReceipt{
		ProjectKey:     project.Key,
		Excluded:       project.MemoryExcluded,
		IndexingQueued: queued,
	}, nil
}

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

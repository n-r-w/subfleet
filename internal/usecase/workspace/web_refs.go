package workspace

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// ProjectRefs lists refs for a known project in the Workbench contract.
func (s *Service) ProjectRefs(ctx context.Context, key string) (web.ProjectRefs, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return web.ProjectRefs{}, err
	}
	if p.IsGit() {
		if verifyErr := s.verifyProjectMain(ctx, p); verifyErr != nil {
			return web.ProjectRefs{}, verifyErr
		}
	}
	return s.queryRefView(ctx, p)
}

// PathRefs lists refs for a browsed directory without registering it.
func (s *Service) PathRefs(ctx context.Context, path string) (web.ProjectRefs, error) {
	p, err := s.resolvePath(ctx, path)
	if err != nil {
		return web.ProjectRefs{}, err
	}
	return s.queryRefView(ctx, p)
}

// FetchProjectRefs refreshes the selected remote for a known project.
func (s *Service) FetchProjectRefs(ctx context.Context, key string, remote mo.Option[string]) (web.ProjectRefs, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return web.ProjectRefs{}, err
	}
	return s.fetchProjectRefs(ctx, p, remote)
}

// FetchPathRefs refreshes the selected remote without registering the directory.
func (s *Service) FetchPathRefs(ctx context.Context, path string, remote mo.Option[string]) (web.ProjectRefs, error) {
	p, err := s.resolvePath(ctx, path)
	if err != nil {
		return web.ProjectRefs{}, err
	}
	return s.fetchProjectRefs(ctx, p, remote)
}

// queryRefView reads and projects the classified refs of a resolved project.
func (s *Service) queryRefView(ctx context.Context, p workspace.Project) (web.ProjectRefs, error) {
	refs, err := s.projectRefs(ctx, p)
	if err != nil {
		return web.ProjectRefs{}, err
	}
	return projectRefView(refs), nil
}

// projectRefView maps the values needed by the branch picker.
func projectRefView(refs projectGitRefs) web.ProjectRefs {
	return web.ProjectRefs{
		Remote:        refs.Refs.Remote,
		Local:         refs.Refs.Local,
		Default:       refs.Refs.PickerDefault,
		DefaultBranch: refs.Refs.DefaultBranch,
		HasRemote:     len(refs.Refs.Remotes) > 0,
		MainBranch:    refs.MainBranch,
		Occupancy:     refs.Occupancy,
	}
}

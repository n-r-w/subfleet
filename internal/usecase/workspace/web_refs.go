package workspace

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// ProjectRefs lists refs for a known project in the Workbench contract.
func (s *Service) ProjectRefs(ctx context.Context, key string) (web.ProjectRefs, error) {
	return webRefs(s.GetProjectGitRefs(ctx, key))
}

// PathRefs lists refs for a browsed directory without registering it.
func (s *Service) PathRefs(ctx context.Context, path string) (web.ProjectRefs, error) {
	return webRefs(s.InspectGitRefsByPath(ctx, path))
}

// FetchProjectRefs refreshes the selected remote for a known project.
func (s *Service) FetchProjectRefs(ctx context.Context, key string, remote mo.Option[string]) (web.ProjectRefs, error) {
	return webRefs(s.FetchProjectGitRefs(ctx, key, remote))
}

// FetchPathRefs refreshes the selected remote without registering the directory.
func (s *Service) FetchPathRefs(ctx context.Context, path string, remote mo.Option[string]) (web.ProjectRefs, error) {
	return webRefs(s.FetchGitRefsByPath(ctx, path, remote))
}

// webRefs drops internal Git inventory facts while retaining cached ref choices on failure.
func webRefs(refs ProjectGitRefs, err error) (web.ProjectRefs, error) {
	if failure, ok := errors.AsType[*GitFetchError](err); ok {
		return web.ProjectRefs{}, &web.GitFetchError{
			Cause:  err,
			Cached: projectRefView(failure.CachedRefs),
		}
	}
	return projectRefView(refs), err
}

// projectRefView maps the values needed by the branch picker.
func projectRefView(refs ProjectGitRefs) web.ProjectRefs {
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

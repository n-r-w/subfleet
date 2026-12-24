package workspace

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

const (
	// sharedFetchTimeout bounds the shared Git write independently of HTTP waiters.
	sharedFetchTimeout = 30 * time.Second
)

// projectGitRefs combines Git's ref lists with classified branch occupancy.
type projectGitRefs struct {
	// Refs contains Git's observed values.
	Refs RawGitRefs
	// Occupancy matches local branch names to existing checkouts.
	Occupancy map[string]workspace.BranchOccupancy
	// MainBranch is the main checkout's observed branch, when attached.
	MainBranch mo.Option[string]
}

// fetchProjectRefs preserves cached choices if a refresh fails.
func (s *Service) fetchProjectRefs(
	ctx context.Context,
	p workspace.Project,
	remote mo.Option[string],
) (web.ProjectRefs, error) {
	if p.IsGit() {
		if verifyErr := s.verifyProjectMain(ctx, p); verifyErr != nil {
			return web.ProjectRefs{}, verifyErr
		}
	}
	cached, err := s.projectRefs(ctx, p)
	if err != nil {
		return web.ProjectRefs{}, err
	}
	name := remote.OrElse(cached.Refs.DefaultRemote.OrEmpty())
	if name == "" {
		return projectRefView(cached), nil
	}
	if !slices.Contains(cached.Refs.Remotes, name) {
		return web.ProjectRefs{}, fmt.Errorf("%w: remote %q is not configured", workspace.ErrInvalidRequest, name)
	}
	if fetchErr := s.fetchRemote(ctx, p.RootPath, name); fetchErr != nil {
		if ctx.Err() != nil {
			return web.ProjectRefs{}, ctx.Err()
		}
		return web.ProjectRefs{}, &web.GitFetchError{
			Cause:  fetchErr,
			Cached: projectRefView(cached),
		}
	}
	return s.queryRefView(ctx, p)
}

// fetchRemote coalesces concurrent Git writes to the same repository and remote.
func (s *Service) fetchRemote(ctx context.Context, root, remote string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result := s.fetches.DoChan(root+"\x00"+remote, func() (any, error) {
		return nil, s.runSharedFetch(context.WithoutCancel(ctx), root, remote)
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case fetched := <-result:
		if err := ctx.Err(); err != nil {
			return err
		}
		return fetched.Err
	}
}

// runSharedFetch binds the actual Git process to the daemon and a hard timeout.
func (s *Service) runSharedFetch(ctx context.Context, root, remote string) error {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return workspace.ErrDaemonShuttingDown
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(ctx, sharedFetchTimeout)
	defer cancel()
	go func() {
		select {
		case <-s.stopping:
			cancel()
		case <-ctx.Done():
		}
	}()
	return s.git.FetchRemote(ctx, root, remote)
}

// projectRefs classifies raw occupancy against only the project's currently registered checkouts.
func (s *Service) projectRefs(ctx context.Context, p workspace.Project) (projectGitRefs, error) {
	if !p.IsGit() {
		return projectGitRefs{}, workspace.ErrNotGitProject
	}
	refs, err := s.git.ListRefs(ctx, p.RootPath)
	if err != nil {
		return projectGitRefs{}, err
	}
	trees, err := s.repo.ListProjectWorktrees(ctx, p.Key)
	if err != nil {
		return projectGitRefs{}, err
	}
	return classifyRefs(refs, trees), nil
}

// classifyRefs annotates raw occupancy without dropping prunable entries.
func classifyRefs(refs RawGitRefs, trees []workspace.Worktree) projectGitRefs {
	ids := make(map[string]string, len(trees))
	for i := range trees {
		tree := &trees[i]
		if tree.Status != workspace.WorktreeStatusRemoved {
			ids[tree.Path] = tree.ID
		}
	}
	result := projectGitRefs{
		Refs:       refs,
		Occupancy:  make(map[string]workspace.BranchOccupancy),
		MainBranch: mo.None[string](),
	}
	for _, entry := range refs.Worktrees {
		branch, ok := entry.Branch.Get()
		if !ok || entry.Bare {
			continue
		}
		id, registered := ids[entry.Path]
		kind := workspace.OccupancyExternalWorktree
		switch {
		case entry.IsMain:
			kind = workspace.OccupancyMainCheckout
			result.MainBranch = mo.Some(branch)
		case registered:
			kind = workspace.OccupancyRegisteredWorktree
		}
		// Git lists the main checkout first; do not discard its occupancy if a branch is duplicated.
		if _, present := result.Occupancy[branch]; !present {
			result.Occupancy[branch] = workspace.BranchOccupancy{
				Kind:       kind,
				Path:       entry.Path,
				WorktreeID: mo.TupleToOption(id, registered),
				Prunable:   entry.Prunable,
			}
		}
	}
	return result
}

// selectRef resolves a validated picker ref without treating an arbitrary Git revision as a branch.
func selectRef(refs RawGitRefs, selected string) (workspace.GitRef, error) {
	for _, group := range [...][]workspace.GitRef{refs.Local, refs.Remote} {
		for i := range group {
			if selected == group[i].Ref {
				return group[i], nil
			}
		}
	}
	return workspace.GitRef{}, fmt.Errorf("%w: unknown base ref %q", workspace.ErrInvalidRequest, selected)
}

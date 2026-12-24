package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

const (
	// sharedFetchTimeout bounds the shared Git write independently of HTTP waiters.
	sharedFetchTimeout = 30 * time.Second
	// localRefPrefix names full local branch refs.
	localRefPrefix = "refs/heads/"
	// remoteRefPrefix names full remote-tracking refs.
	remoteRefPrefix = "refs/remotes/"
)

// ProjectGitRefs combines Git's ref lists with classified branch occupancy.
type ProjectGitRefs struct {
	// Refs contains Git's observed values.
	Refs RawGitRefs
	// Occupancy matches local branch names to existing checkouts.
	Occupancy map[string]workspace.BranchOccupancy
	// MainBranch is the main checkout's observed branch, when attached.
	MainBranch mo.Option[string]
}

// GetProjectGitRefs lists refs for a registered or active project.
func (s *Service) GetProjectGitRefs(ctx context.Context, key string) (ProjectGitRefs, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	if p.IsGit() {
		if verifyErr := s.verifyProjectMain(ctx, p); verifyErr != nil {
			return ProjectGitRefs{}, verifyErr
		}
	}
	return s.projectRefs(ctx, p)
}

// InspectGitRefsByPath lists refs without creating a registry row.
func (s *Service) InspectGitRefsByPath(ctx context.Context, path string) (ProjectGitRefs, error) {
	p, err := s.resolvePath(ctx, path)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	return s.projectRefs(ctx, p)
}

// FetchProjectGitRefs refreshes an existing project's selected remote.
func (s *Service) FetchProjectGitRefs(
	ctx context.Context,
	key string,
	remote mo.Option[string],
) (ProjectGitRefs, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	return s.fetchProjectRefs(ctx, p, remote)
}

// FetchGitRefsByPath refreshes Git refs without registering the project.
func (s *Service) FetchGitRefsByPath(
	ctx context.Context,
	path string,
	remote mo.Option[string],
) (ProjectGitRefs, error) {
	p, err := s.resolvePath(ctx, path)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	return s.fetchProjectRefs(ctx, p, remote)
}

// fetchProjectRefs preserves cached choices if a refresh fails.
func (s *Service) fetchProjectRefs(
	ctx context.Context,
	p workspace.Project,
	remote mo.Option[string],
) (ProjectGitRefs, error) {
	if p.IsGit() {
		if verifyErr := s.verifyProjectMain(ctx, p); verifyErr != nil {
			return ProjectGitRefs{}, verifyErr
		}
	}
	cached, err := s.projectRefs(ctx, p)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	name := remote.OrElse(cached.Refs.DefaultRemote.OrEmpty())
	if name == "" {
		return cached, nil
	}
	if !slices.Contains(cached.Refs.Remotes, name) {
		return ProjectGitRefs{}, fmt.Errorf("%w: remote %q is not configured", workspace.ErrInvalidRequest, name)
	}
	if fetchErr := s.fetchRemote(ctx, p.RootPath, name); fetchErr != nil {
		if ctx.Err() != nil {
			return ProjectGitRefs{}, ctx.Err()
		}
		return cached, &GitFetchError{
			Cause:      fetchErr,
			CachedRefs: cached,
		}
	}
	return s.projectRefs(ctx, p)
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
func (s *Service) projectRefs(ctx context.Context, p workspace.Project) (ProjectGitRefs, error) {
	if !p.IsGit() {
		return ProjectGitRefs{}, workspace.ErrNotGitProject
	}
	refs, err := s.git.ListRefs(ctx, p.RootPath)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	trees, err := s.repo.ListProjectWorktrees(ctx, p.Key)
	if err != nil {
		return ProjectGitRefs{}, err
	}
	return classifyRefs(refs, trees), nil
}

// classifyRefs annotates raw occupancy without dropping prunable entries.
func classifyRefs(refs RawGitRefs, trees []workspace.Worktree) ProjectGitRefs {
	ids := make(map[string]string, len(trees))
	for i := range trees {
		tree := &trees[i]
		if tree.Status != workspace.WorktreeStatusRemoved {
			ids[tree.Path] = tree.ID
		}
	}
	result := ProjectGitRefs{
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
	for i := range refs.Remote {
		if selected == remoteRefPrefix+refs.Remote[i].Name {
			return refs.Remote[i], nil
		}
	}
	for i := range refs.Local {
		if selected == localRefPrefix+refs.Local[i].Name {
			return refs.Local[i], nil
		}
	}
	return workspace.GitRef{}, fmt.Errorf("%w: unknown base ref %q", workspace.ErrInvalidRequest, selected)
}

// shortBranch strips the owning remote name from a selected remote branch.
func shortBranch(ref workspace.GitRef) (string, error) {
	if remote, ok := ref.Remote.Get(); ok {
		branch, found := strings.CutPrefix(ref.Name, remote+"/")
		if !found || branch == "" {
			return "", errors.New("remote ref has no local branch name")
		}
		return branch, nil
	}
	return ref.Name, nil
}

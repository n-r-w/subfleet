package checkout

import (
	"context"
	"errors"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// reviewCheckoutError preserves directory diagnostics under review policy.
func reviewCheckoutError(err error) error {
	if errors.Is(err, workspace.ErrWorkingDirectoryProtected) {
		return errors.Join(review.ErrProtected, err)
	}
	if errors.Is(err, workspace.ErrStaleCheckout) {
		return errors.Join(review.ErrStale, err)
	}
	if errors.Is(err, workspace.ErrMissingWorkingDirectory) {
		return errors.Join(review.ErrMissingDirectory, err)
	}
	if errors.Is(err, workspace.ErrNotGitProject) {
		return errors.Join(review.ErrNotRepository, err)
	}
	return err
}

// TaskMentionDirectory admits registered task directories even without Git metadata.
func (s *Service) TaskMentionDirectory(ctx context.Context, task string) (string, error) {
	dir, err := s.ResolveTaskDirectory(ctx, task)
	return dir, reviewCheckoutError(err)
}

// selectOrigin requires membership in the visible task, even for an unrelated checkout.
func (s *Service) selectOrigin(
	ctx context.Context, task string, session mo.Option[string],
) ([]ReviewOrigin, int, error) {
	origins, err := s.origins.ReviewDirectories(ctx, task)
	if err != nil {
		return nil, 0, err
	}
	if len(origins) == 0 {
		return nil, 0, review.ErrUnknownTask
	}
	index := slices.IndexFunc(origins, func(o ReviewOrigin) bool { return o.SessionID == session })
	if index < 0 {
		return nil, 0, review.ErrUnknownSession
	}
	return origins, index, nil
}

// SelectReviewOrigins preserves query order for workspace grouping and explicit member mentions.
func (s *Service) SelectReviewOrigins(
	ctx context.Context, task string, session mo.Option[string],
) ([]workbench.ReviewOrigin, int, error) {
	origins, index, err := s.selectOrigin(ctx, task, session)
	if err != nil {
		return nil, 0, err
	}
	rows := make([]workbench.ReviewOrigin, len(origins))
	for i, origin := range origins {
		rows[i] = workbench.ReviewOrigin(origin)
	}
	return rows, index, nil
}

// ReviewWorktree discovers an origin's root without requiring history or branch metadata.
func (s *Service) ReviewWorktree(ctx context.Context, cwd string) (string, error) {
	return s.roots.Worktree(ctx, cwd)
}

// InspectReviewCheckout rejects roots that changed between discovery and Git observation.
func (s *Service) InspectReviewCheckout(ctx context.Context, root string) (workspace.CheckoutInfo, error) {
	info, err := s.git.InspectCheckout(ctx, root)
	if err != nil {
		return workspace.CheckoutInfo{}, err
	}
	if info.Root != root || info.MissingOnDisk || info.GitCommonDir.IsNone() {
		return workspace.CheckoutInfo{}, review.ErrStale
	}
	return info, nil
}

// selection identifies the requested owner independently of the caller's projection.
type selection struct {
	path    mo.Option[string] // Canonical repository sibling.
	task    string            // Visible task ID.
	session mo.Option[string] // Exact member, if requested.
	project mo.Option[string] // Registered project key.
	tree    mo.Option[string] // Linked project worktree ID.
}

// reviewOwner translates the workbench selection for reads and saves.
func reviewOwner(target workbench.ReviewSelection) selection {
	return selection{
		task:    target.TaskID,
		session: target.SessionID,
		project: target.ProjectKey,
		tree:    target.WorktreeID,
		path:    target.WorktreePath,
	}
}

// liveRoot carries facts from discovery, before any optional binding lookup.
type liveRoot struct {
	info    mo.Option[workspace.CheckoutInfo] // Identity already verified during path admission.
	path    string                            // Git top level.
	cwd     string                            // Physical origin for watch containment.
	project mo.Option[string]                 // Required project registration, absent for task origins.
	base    mo.Option[string]                 // Recorded project worktree base.
}

// pathRoot authorizes a live selection against the owning task or registered project.
func (s *Service) pathRoot(
	ctx context.Context,
	task string,
	projectKey mo.Option[string],
	path string,
) (liveRoot, error) {
	anchor, err := s.inventoryAnchor(ctx, task, projectKey)
	if err != nil {
		return liveRoot{}, reviewCheckoutError(err)
	}
	row, err := s.verifyWorktreePath(ctx, anchor, path, false)
	if err != nil {
		return liveRoot{}, reviewCheckoutError(err)
	}
	return liveRoot{
		path:    path,
		cwd:     path,
		info:    mo.Some(row.Info),
		project: mo.None[string](),
		base:    mo.None[string](),
	}, nil
}

// discoverRoot accepts subdirectories for task origins but requires exact project roots.
func (s *Service) discoverRoot(ctx context.Context, target selection) (liveRoot, error) {
	if path, ok := target.path.Get(); ok {
		return s.pathRoot(ctx, target.task, target.project, path)
	}
	if key, ok := target.project.Get(); ok {
		p, err := s.resolveProjectCheckout(ctx, key, target.tree)
		if err != nil {
			return liveRoot{}, reviewCheckoutError(err)
		}
		if p.GitCommonDir.IsNone() {
			return liveRoot{}, review.ErrNotRepository
		}
		root, err := s.roots.Worktree(ctx, p.PhysicalCWD)
		if err != nil {
			return liveRoot{}, err
		}
		if root != p.PhysicalCWD {
			return liveRoot{}, review.ErrStale
		}
		return liveRoot{
			info:    mo.None[workspace.CheckoutInfo](),
			path:    root,
			cwd:     p.PhysicalCWD,
			project: mo.Some(p.ProjectKey),
			base:    p.BaseRef,
		}, nil
	}
	origins, index, err := s.selectOrigin(ctx, target.task, target.session)
	if err != nil {
		return liveRoot{}, err
	}
	cwd := origins[index].PhysicalCWD
	root, err := s.roots.Worktree(ctx, cwd)
	if err != nil {
		return liveRoot{}, err
	}
	return liveRoot{
		info:    mo.None[workspace.CheckoutInfo](),
		path:    root,
		cwd:     cwd,
		project: mo.None[string](),
		base:    mo.None[string](),
	}, nil
}

// selectedRoot checks the caller's precondition only after live discovery.
func (s *Service) selectedRoot(ctx context.Context, target selection, expected mo.Option[string]) (liveRoot, error) {
	root, err := s.discoverRoot(ctx, target)
	if err != nil {
		return liveRoot{}, err
	}
	if path, pinned := expected.Get(); pinned && path != root.path {
		return liveRoot{}, review.ErrStale
	}
	return root, nil
}

// verifyRoot requires live Git identity for writes and file access, not just root discovery.
func (s *Service) verifyRoot(
	ctx context.Context, target selection, expected string,
) (liveRoot, workspace.CheckoutInfo, error) {
	root, err := s.selectedRoot(ctx, target, mo.Some(expected))
	if err != nil || root.project.IsSome() {
		return root, workspace.CheckoutInfo{}, err
	}
	if info, ok := root.info.Get(); ok {
		return root, info, nil
	}
	info, err := s.InspectReviewCheckout(ctx, root.path)
	return root, info, err
}

// ResolveReviewRoot leaves branch observations lazy for plain comparisons.
func (s *Service) ResolveReviewRoot(
	ctx context.Context, target workbench.ReviewSelection, expected mo.Option[string],
) (workbench.ReviewRoot, error) {
	root, err := s.selectedRoot(ctx, reviewOwner(target), expected)
	if err != nil {
		return workbench.ReviewRoot{}, err
	}
	if info, ok := root.info.Get(); ok {
		root.project, root.base, err = s.ResolveCheckoutBinding(ctx, info)
		if err != nil {
			return workbench.ReviewRoot{}, err
		}
	}
	return workbench.ReviewRoot{
		Checkout:   root.info,
		Path:       root.path,
		ProjectKey: root.project,
		BaseRef:    root.base,
	}, nil
}

// VerifyDiffRoot authorizes a conditional working-tree save.
func (s *Service) VerifyDiffRoot(ctx context.Context, target workbench.ReviewSelection, expected string) error {
	_, _, err := s.verifyRoot(ctx, reviewOwner(target), expected)
	return err
}

// VerifyFileRoot validates a review source or grant without resolving optional bindings.
func (s *Service) VerifyFileRoot(ctx context.Context, target webfile.FileCheckout) error {
	root, _, err := s.verifyRoot(ctx, selection{
		task:    target.TaskID,
		session: target.SessionID,
		project: target.ProjectKey,
		tree:    target.WorktreeID,
		path:    target.WorktreePath,
	}, target.ExpectedRoot)
	if err == nil && target.SessionID.IsSome() {
		return reviewCheckoutError(s.checkMemberGuard(ctx, root.cwd))
	}
	return err
}

// AuthorizeCheckout enriches the verified root with the binding needed by Git commands.
func (s *Service) AuthorizeCheckout(
	ctx context.Context, target gitops.CheckoutAuthTarget,
) (gitops.AuthorizedCheckout, error) {
	root, info, err := s.verifyRoot(ctx, selection{
		task:    target.TaskID.OrEmpty(),
		session: target.SessionID,
		project: target.ProjectKey,
		tree:    target.WorktreeID,
		path:    target.WorktreePath,
	}, target.ExpectedRoot)
	if err != nil {
		return gitops.AuthorizedCheckout{}, err
	}
	key, base := root.project, root.base
	if key.IsNone() {
		key, base, err = s.ResolveCheckoutBinding(ctx, info)
		if err != nil {
			return gitops.AuthorizedCheckout{}, err
		}
	}
	return gitops.AuthorizedCheckout{
		Root:            root.path,
		ProjectKey:      key,
		WorktreeBaseRef: base,
	}, nil
}

// inventoryAnchor shares the verified repository authority of discovery and observation.
func (s *Service) inventoryAnchor(
	ctx context.Context,
	task string,
	project mo.Option[string],
) (workbench.TaskRepoAnchor, error) {
	if key, ok := project.Get(); ok {
		return s.resolveProjectAnchor(ctx, key)
	}
	origins, _, err := s.SelectReviewOrigins(ctx, task, mo.None[string]())
	if err != nil {
		return workbench.TaskRepoAnchor{}, err
	}
	anchor, _, err := s.ResolveTaskAnchor(ctx, origins)
	return anchor, err
}

// ResolveWorktreeInventoryRoot returns a live working tree, never its metadata directory.
func (s *Service) ResolveWorktreeInventoryRoot(ctx context.Context, owner liveworkspace.ReviewOwner) (string, error) {
	anchor, err := s.inventoryAnchor(ctx, owner.TaskID, owner.ProjectKey)
	return anchor.Root, err
}

// ResolveCheckoutIdentityDir verifies the selected directory even for non-Git owners.
func (s *Service) ResolveCheckoutIdentityDir(ctx context.Context, owner liveworkspace.ReviewOwner) (string, error) {
	if key, ok := owner.ProjectKey.Get(); ok {
		return s.ResolveProjectCheckoutDirectory(ctx, key, owner.WorktreeID, owner.WorktreePath)
	}
	return s.ResolveTaskCheckoutDirectory(ctx, owner.TaskID, owner.SessionID, owner.WorktreePath)
}

// ResolveReviewWatch additionally requires the watched task origin to remain inside its Git root.
func (s *Service) ResolveReviewWatch(ctx context.Context, owner liveworkspace.ReviewOwner) (string, error) {
	root, err := s.discoverRoot(ctx, selection{
		task:    owner.TaskID,
		session: owner.SessionID,
		project: owner.ProjectKey,
		tree:    owner.WorktreeID,
		path:    owner.WorktreePath,
	})
	if err != nil || root.project.IsSome() || root.info.IsSome() {
		return root.path, err
	}
	if !workspace.ContainsPath(root.path, root.cwd) {
		return "", review.ErrStale
	}
	_, err = s.InspectReviewCheckout(ctx, root.path)
	return root.path, err
}

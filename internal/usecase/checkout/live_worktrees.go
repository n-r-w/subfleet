package checkout

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
	workspaceuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// CheckoutGuarded checks provisioning and removal exclusions for member navigation.
func (s *Service) CheckoutGuarded(ctx context.Context, path string) (bool, error) {
	return s.repo.CheckoutGuarded(ctx, path)
}

// ListProjectLiveWorktrees requires a registered and verified main checkout.
func (s *Service) ListProjectLiveWorktrees(ctx context.Context, key string) ([]workspaceuc.LiveWorktree, error) {
	anchor, err := s.resolveProjectAnchor(ctx, key)
	if err != nil {
		return nil, err
	}
	return s.listVerifiedWorktrees(ctx, anchor, mo.None[string]())
}

// ListTaskLiveWorktrees includes main only when it is an alternate to the chat checkout.
func (s *Service) ListTaskLiveWorktrees(
	ctx context.Context,
	anchor workbench.TaskRepoAnchor,
	launchRoot mo.Option[string],
) ([]workbench.LiveWorktree, error) {
	rows, err := s.listVerifiedWorktrees(ctx, anchor, launchRoot)
	if err != nil {
		return nil, err
	}
	result := make([]workbench.LiveWorktree, len(rows))
	for i := range rows {
		row := &rows[i]
		result[i] = workbench.LiveWorktree{
			Info:         row.Info,
			PhysicalPath: row.PhysicalPath,
		}
	}
	return result, nil
}

// inventoryPath filters raw Git metadata before applying host policy to a sibling.
func (s *Service) inventoryPath(
	ctx context.Context,
	anchor workbench.TaskRepoAnchor,
	e workspace.LinkedWorktreeEntry,
) string {
	if !e.EligibleForInspection(s.agentScratchPatterns, anchor.AllowMain) || e.IsMain && e.Path == anchor.GitCommonDir {
		return ""
	}
	physical, err := s.dirs.ResolveWorkingDirectory(e.Path)
	if err != nil {
		slog.DebugContext(ctx, "resolve worktree inventory path", "path", e.Path, "error", err)
		return ""
	}
	return physical
}

// inspectEntry verifies the inventory role and common directory against live Git facts.
func (s *Service) inspectEntry(
	ctx context.Context,
	anchor workbench.TaskRepoAnchor,
	e workspace.LinkedWorktreeEntry,
	path string,
) (workspaceuc.LiveWorktree, error) {
	info, err := s.git.InspectCheckout(ctx, path)
	if err != nil {
		return workspaceuc.LiveWorktree{}, checkoutDirectoryError(err)
	}
	matches := info.MatchesLinked(path, mo.Some(anchor.GitCommonDir))
	if e.IsMain {
		matches = anchor.AllowMain && info.MatchesMain(path, anchor.GitCommonDir)
	}
	if !matches {
		return workspaceuc.LiveWorktree{}, workspace.ErrStaleCheckout
	}
	return workspaceuc.LiveWorktree{
		PhysicalPath: path,
		Entry:        e,
		Info:         info,
	}, nil
}

// listVerifiedWorktrees isolates sibling failures but never hides a failed lifecycle guard read.
func (s *Service) listVerifiedWorktrees(
	ctx context.Context,
	anchor workbench.TaskRepoAnchor,
	launchRoot mo.Option[string],
) ([]workspaceuc.LiveWorktree, error) {
	entries, err := s.git.ListLinkedWorktrees(ctx, anchor.Root)
	if err != nil {
		return nil, err
	}
	var rows []workspaceuc.LiveWorktree
	seen := make(map[string]bool)
	// The launch checkout is already observed; a fallback anchor can still be an alternate.
	if root, ok := launchRoot.Get(); ok {
		seen[root] = true
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		path := s.inventoryPath(ctx, anchor, entry)
		if path == "" || seen[path] {
			continue
		}
		guarded, guardErr := s.CheckoutGuarded(ctx, path)
		if guardErr != nil {
			return nil, guardErr
		}
		if guarded {
			continue
		}
		row, inspectErr := s.inspectEntry(ctx, anchor, entry, path)
		if inspectErr != nil {
			slog.DebugContext(ctx, "inspect worktree inventory path", "path", path, "error", inspectErr)
			continue
		}
		seen[path] = true
		rows = append(rows, row)
	}
	// Both rosters preserve this order after filtering claimed paths.
	slices.SortFunc(rows, func(a, b workspaceuc.LiveWorktree) int {
		if a.Info.Detached != b.Info.Detached {
			if a.Info.Detached {
				return 1
			}
			return -1
		}
		return cmp.Or(
			cmp.Compare(a.Info.Branch.OrEmpty(), b.Info.Branch.OrEmpty()),
			cmp.Compare(a.PhysicalPath, b.PhysicalPath),
		)
	})
	return rows, ctx.Err()
}

// VerifyProjectWorktreePath verifies the main checkout before admitting a linked selection.
func (s *Service) VerifyProjectWorktreePath(ctx context.Context, key, path string) (workspaceuc.LiveWorktree, error) {
	anchor, err := s.resolveProjectAnchor(ctx, key)
	if err != nil {
		return workspaceuc.LiveWorktree{}, err
	}
	return s.verifyWorktreePath(ctx, anchor, path, false)
}

// VerifyImportCandidate uses the already resolved project and canonical import path.
func (s *Service) VerifyImportCandidate(
	ctx context.Context,
	root, common, path string,
) (workspaceuc.LiveWorktree, error) {
	anchor := workbench.TaskRepoAnchor{
		Root:         root,
		GitCommonDir: common,
		AllowMain:    false,
	}
	row, err := s.verifyWorktreePath(ctx, anchor, path, true)
	if errors.Is(err, workspace.ErrStaleCheckout) {
		return workspaceuc.LiveWorktree{}, errors.Join(workspace.ErrImportNotEligible, err)
	}
	return row, err
}

// verifyWorktreePath checks the requested directory before consulting Git's current inventory.
func (s *Service) verifyWorktreePath(
	ctx context.Context,
	anchor workbench.TaskRepoAnchor,
	path string,
	importing bool,
) (workspaceuc.LiveWorktree, error) {
	if !importing {
		physical, err := s.dirs.ResolveWorkingDirectory(path)
		if err != nil {
			return workspaceuc.LiveWorktree{}, checkoutDirectoryError(err)
		}
		if physical != path {
			return workspaceuc.LiveWorktree{}, workspace.ErrStaleCheckout
		}
	}
	guarded, err := s.CheckoutGuarded(ctx, path)
	if err != nil {
		return workspaceuc.LiveWorktree{}, err
	}
	if guarded {
		return workspaceuc.LiveWorktree{}, workspace.ErrStaleCheckout
	}
	return s.verifyInventoryEntry(ctx, anchor, path, importing)
}

// verifyInventoryEntry requires matching live membership before checking the effective top level.
func (s *Service) verifyInventoryEntry(
	ctx context.Context,
	anchor workbench.TaskRepoAnchor,
	path string,
	importing bool,
) (workspaceuc.LiveWorktree, error) {
	entries, err := s.git.ListLinkedWorktrees(ctx, anchor.Root)
	if err != nil {
		return workspaceuc.LiveWorktree{}, err
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return workspaceuc.LiveWorktree{}, ctx.Err()
		}
		if s.inventoryPath(ctx, anchor, entry) != path {
			continue
		}
		row, inspectErr := s.inspectEntry(ctx, anchor, entry, path)
		if inspectErr != nil {
			return workspaceuc.LiveWorktree{}, inspectErr
		}
		if importing && (!entry.EligibleForImport(s.agentScratchPatterns) || row.Info.Branch != entry.Branch) {
			return workspaceuc.LiveWorktree{}, workspace.ErrImportNotEligible
		}
		if topErr := s.checkTopLevel(ctx, path); topErr != nil {
			return workspaceuc.LiveWorktree{}, topErr
		}
		return row, nil
	}
	if ctx.Err() != nil {
		return workspaceuc.LiveWorktree{}, ctx.Err()
	}
	return workspaceuc.LiveWorktree{}, workspace.ErrStaleCheckout
}

// checkTopLevel rejects core.worktree redirects while retaining host policy diagnostics.
func (s *Service) checkTopLevel(ctx context.Context, path string) error {
	top, err := s.roots.Worktree(ctx, path)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, review.ErrProtected):
		return errors.Join(workspace.ErrWorkingDirectoryProtected, err)
	case errors.Is(err, review.ErrMissingDirectory):
		return errors.Join(workspace.ErrMissingWorkingDirectory, err)
	case err != nil || top != path:
		return errors.Join(workspace.ErrStaleCheckout, err)
	default:
		return nil
	}
}

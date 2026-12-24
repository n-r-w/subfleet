package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// SweepInterruptedWorktrees reconciles interrupted provisions and retires stale operation output on startup.
func (s *Service) SweepInterruptedWorktrees(ctx context.Context) error {
	entries, err := os.ReadDir(s.options.TempOpsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var failures error
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(
			entry.Name(),
			operationLogSuffix,
		); ok && safeOperationID.MatchString(id) &&
			!entry.IsDir() {
			failures = errors.Join(failures, os.Remove(filepath.Join(s.options.TempOpsDir, entry.Name())))
		}
	}
	worktrees, err := s.repo.ListCreatingWorktrees(ctx)
	if err != nil {
		return errors.Join(failures, err)
	}
	for i := range worktrees {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errors.Join(failures, ctxErr)
		}
		w := &worktrees[i]
		p, cleanupErr := s.repo.GetProject(ctx, w.ProjectKey)
		if cleanupErr == nil {
			cleanupErr = s.rollbackWorktree(ctx, p, *w)
		}
		if cleanupErr != nil {
			failures = errors.Join(failures, fmt.Errorf("reconcile interrupted checkout %q: %w", w.Path, cleanupErr))
		}
	}
	return failures
}

// rollbackWorktree reconciles observed Git state rather than relying on a subprocess exit status.
func (s *Service) rollbackWorktree(ctx context.Context, p workspace.Project, w workspace.Worktree) error {
	if err := s.verifyProjectMain(ctx, p); err != nil {
		return s.recordCleanupFailure(ctx, w, err)
	}
	entries, err := s.git.ListLinkedWorktrees(ctx, p.RootPath)
	if err != nil {
		return s.recordCleanupFailure(ctx, w, err)
	}
	if ownsLinkedEntry(entries, w.Path) {
		entries, err = s.removeInterruptedCheckout(ctx, p, w.Path)
		if err != nil {
			return s.recordCleanupFailure(ctx, w, err)
		}
	}
	// Never touch an unregistered directory. Ref rollback also requires the target to be absent on disk.
	branchErr := s.rollbackCreatedBranch(ctx, p, w, entries)
	return errors.Join(branchErr, s.repo.DeleteCreatingWorktree(ctx, w.ID))
}

// removeInterruptedCheckout revalidates the owned target before removal and observes the resulting Git state.
func (s *Service) removeInterruptedCheckout(
	ctx context.Context,
	p workspace.Project,
	path string,
) ([]workspace.LinkedWorktreeEntry, error) {
	evidence, entries, err := s.observeRemoval(ctx, p, path)
	if err != nil {
		return nil, err
	}
	entry, found := evidence.Entry.Get()
	if !found {
		return entries, nil
	}
	if entry.Locked {
		return nil, workspace.ErrWorktreeLocked
	}
	if removeErr := s.git.RemoveWorktree(ctx, p.RootPath, path, true); removeErr != nil {
		return nil, removeErr
	}
	entries, err = s.git.ListLinkedWorktrees(ctx, p.RootPath)
	if err == nil && ownsLinkedEntry(entries, path) {
		return nil, workspace.ErrWorktreeBusy
	}
	return entries, err
}

// ownsLinkedEntry proves Git has registered the target as a worktree belonging to this project.
func ownsLinkedEntry(entries []workspace.LinkedWorktreeEntry, path string) bool {
	for _, entry := range entries {
		if entry.Path == path && !entry.Bare && !entry.IsMain {
			return true
		}
	}
	return false
}

// rollbackCreatedBranch conditionally deletes only the recorded branch tip after checkout teardown.
func (s *Service) rollbackCreatedBranch(
	ctx context.Context,
	p workspace.Project,
	w workspace.Worktree,
	entries []workspace.LinkedWorktreeEntry,
) error {
	branch, oid := w.CreatedBranch.OrEmpty(), w.CreatedBranchOID.OrEmpty()
	if branch == "" || oid == "" {
		return nil
	}
	for _, entry := range entries {
		if entry.Path == w.Path || entry.Branch.OrEmpty() == branch {
			return nil
		}
	}
	if _, err := os.Lstat(w.Path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	available, err := s.git.BranchAvailability(ctx, p.GitCommonDir.OrEmpty(), branch)
	if err != nil {
		return err
	}
	if !available.Exists || available.Occupied {
		return nil
	}
	return s.git.DeleteBranchCAS(ctx, p.RootPath, branch, oid)
}

// recordCleanupFailure retains a visible creating row until deliberate cleanup can succeed.
func (s *Service) recordCleanupFailure(ctx context.Context, w workspace.Worktree, cause error) error {
	return errors.Join(cause, s.repo.SetWorktreeCleanupDiagnostic(ctx, w.ID, cause.Error()))
}

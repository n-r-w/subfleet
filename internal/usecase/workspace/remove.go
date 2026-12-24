package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// RemoveRequest binds optional branch deletion to the exact reviewed branch tip.
type RemoveRequest struct {
	// ProjectKey identifies the owning project.
	ProjectKey string
	// WorktreeID identifies the checkout to remove.
	WorktreeID string
	// ForceDiscardUncommitted authorizes removal of tracked or untracked changes.
	ForceDiscardUncommitted bool
	// DeleteBranchName is the opt-in local branch to delete.
	DeleteBranchName string
	// ExpectedBranchOID is the tip reviewed by the operator.
	ExpectedBranchOID string
}

// RemoveResult distinguishes committed disk/registry removal from optional branch deletion.
type RemoveResult struct {
	// WorktreeID identifies the removed registry row.
	WorktreeID string
	// Removed means disk and SQLite removal have already completed.
	Removed bool
	// BranchDeleted indicates the requested CAS completed.
	BranchDeleted bool
	// BranchDeleteError preserves a post-commit branch failure for the operator.
	BranchDeleteError error
	// AffectedTaskIDs lists roots whose checkout state changed.
	AffectedTaskIDs []string
}

// removalEvidence contains the facts needed for targeted teardown.
type removalEvidence struct {
	// Entry is Git's matching linked checkout, when one still exists.
	Entry mo.Option[workspace.LinkedWorktreeEntry]
	// Exists indicates whether the checkout path exists on disk.
	Exists bool
	// Branch is the live branch for the retained history row.
	Branch string
	// Dirty indicates whether force is required and already authorized.
	Dirty bool
}

// RemoveManagedWorktree admits, verifies, and commits removal before optional branch cleanup.
func (s *Service) RemoveManagedWorktree(ctx context.Context, request RemoveRequest) (_ RemoveResult, resultErr error) {
	if err := s.checkClosing(); err != nil {
		return RemoveResult{}, err
	}
	admission, err := s.repo.AdmitWorktreeRemoval(ctx, request.ProjectKey, request.WorktreeID)
	if err != nil {
		return RemoveResult{}, err
	}
	detached := context.WithoutCancel(ctx)
	guardHeld, tracked := true, false
	defer func() {
		if guardHeld {
			resultErr = errors.Join(resultErr, s.repo.ReleaseWorktreeRemovalGuard(detached, request.WorktreeID))
		}
		if tracked {
			s.wg.Done()
		}
	}()
	p, w := admission.Project, admission.Worktree
	evidence, err := s.preflightRemoval(ctx, p, w, request)
	if err != nil {
		return RemoveResult{}, err
	}
	if callerErr := ctx.Err(); callerErr != nil {
		return RemoveResult{}, callerErr
	}
	if admitErr := s.admitTeardown(); admitErr != nil {
		return RemoveResult{}, admitErr
	}
	tracked = true
	affected, err := s.teardownCheckout(detached, admission, evidence)
	if err != nil {
		return RemoveResult{}, err
	}
	guardHeld = false
	s.notifyCheckoutChange(affected)
	result := RemoveResult{
		WorktreeID:        w.ID,
		Removed:           true,
		BranchDeleted:     false,
		BranchDeleteError: nil,
		AffectedTaskIDs:   affected,
	}
	if request.DeleteBranchName != "" {
		result.BranchDeleteError = s.deleteRemovedBranch(detached, p, request)
		result.BranchDeleted = result.BranchDeleteError == nil
		if result.BranchDeleted {
			s.notifyCheckoutChange(affected)
		}
	}
	return result, nil
}

// teardownCheckout drains the exact admitted targets before removing and committing the checkout.
func (s *Service) teardownCheckout(
	ctx context.Context,
	admission RemovalAdmission,
	evidence removalEvidence,
) ([]string, error) {
	p, w := admission.Project, admission.Worktree
	if admission.NeedsDrain {
		targets, err := s.repo.AdmitCheckoutDrain(ctx, w.ID, w.Path)
		if err != nil {
			return nil, err
		}
		if releaseErr := s.execution.ReleaseCheckout(ctx, targets); releaseErr != nil {
			return nil, releaseErr
		}
	}
	if err := s.repo.VerifyCheckoutIdle(ctx, w.ID, w.Path); err != nil {
		return nil, err
	}
	if evidence.Entry.IsSome() {
		if err := s.git.RemoveWorktree(ctx, p.RootPath, w.Path, evidence.Dirty); err != nil {
			return nil, err
		}
	}
	return s.repo.FinalizeWorktreeRemoval(ctx, w.ID, evidence.Branch)
}

// preflightRemoval validates clean/force policy and live branch deletion consent before irreversible work.
func (s *Service) preflightRemoval(
	ctx context.Context,
	p workspace.Project,
	w workspace.Worktree,
	request RemoveRequest,
) (removalEvidence, error) {
	evidence, _, err := s.observeRemoval(ctx, p, w.Path)
	if err != nil {
		return removalEvidence{}, err
	}
	if entry, ok := evidence.Entry.Get(); ok && entry.Locked {
		return removalEvidence{}, workspace.ErrWorktreeLocked
	}
	if !evidence.Exists {
		if request.DeleteBranchName != "" || request.ExpectedBranchOID != "" {
			return removalEvidence{}, workspace.ErrWorktreeBranchChanged
		}
		return evidence, nil
	}
	if evidence.Entry.IsNone() {
		return removalEvidence{}, workspace.ErrWorktreeNotFound
	}
	status, err := s.git.InspectWorktreeStatus(ctx, StatusParams{
		RepoRoot:     p.RootPath,
		WorktreePath: w.Path,
		BaseRef:      w.BaseRef,
	})
	if err != nil {
		return removalEvidence{}, err
	}
	if status.Locked {
		return removalEvidence{}, workspace.ErrWorktreeLocked
	}
	evidence.Dirty = status.ModifiedCount+status.UntrackedCount != 0 || status.DirtySubmodules
	if evidence.Dirty && !request.ForceDiscardUncommitted {
		return removalEvidence{}, &DirtyWorktreeError{Status: status}
	}
	evidence.Branch = status.Branch.OrEmpty()
	if consentErr := verifyDeleteConsent(request, status); consentErr != nil {
		return removalEvidence{}, consentErr
	}
	return evidence, nil
}

// verifyDeleteConsent uses the same authoritative merge and protection results as the status preview.
func verifyDeleteConsent(req RemoveRequest, status workspace.WorktreeGitStatus) error {
	if req.DeleteBranchName == "" && req.ExpectedBranchOID == "" {
		return nil
	}
	if req.DeleteBranchName == "" || req.ExpectedBranchOID == "" || status.Detached ||
		status.Branch.OrEmpty() != req.DeleteBranchName || status.HeadOID.OrEmpty() != req.ExpectedBranchOID {
		return workspace.ErrWorktreeBranchChanged
	}
	if !status.Merged {
		return workspace.ErrWorktreeBranchUnmerged
	}
	if !status.CanDeleteBranch {
		return workspace.ErrWorktreeBranchProtected
	}
	return nil
}

// observeRemoval verifies containment, Git registration and independent nested checkout evidence.
func (s *Service) observeRemoval(
	ctx context.Context,
	p workspace.Project,
	path string,
) (removalEvidence, []workspace.LinkedWorktreeEntry, error) {
	present, err := s.checkRemovalPath(p, path)
	if err != nil {
		return removalEvidence{}, nil, err
	}
	entries, err := s.git.ListLinkedWorktrees(ctx, p.RootPath)
	if err != nil {
		return removalEvidence{}, nil, err
	}
	registered, err := s.repo.ListActiveWorktreePaths(ctx)
	if err != nil {
		return removalEvidence{}, nil, err
	}
	if nestedErr := checkNestedPaths(path, entries, registered); nestedErr != nil {
		return removalEvidence{}, nil, nestedErr
	}
	evidence := removalEvidence{
		Entry:  mo.None[workspace.LinkedWorktreeEntry](),
		Exists: present,
		Branch: "",
		Dirty:  false,
	}
	for _, entry := range entries {
		if entry.Path == path && !entry.IsMain && !entry.Bare {
			evidence.Entry = mo.Some(entry)
			evidence.Branch = entry.Branch.OrEmpty()
			break
		}
	}
	if present && evidence.Entry.IsSome() {
		if verifyErr := s.verifyLiveRemovalTarget(ctx, p, path); verifyErr != nil {
			return removalEvidence{}, nil, verifyErr
		}
	}
	return evidence, entries, nil
}

// checkRemovalPath rejects paths outside the canonical boundary and paths reached through symlinks.
func (s *Service) checkRemovalPath(p workspace.Project, path string) (bool, error) {
	if !p.IsGit() || !workspace.IsStrictlyInside(path, s.options.StorageRoot) ||
		!workspace.DisjointDirectories(
			path,
			p.RootPath,
		) || !workspace.DisjointDirectories(path, p.GitCommonDir.OrEmpty()) {
		return false, workspace.ErrWorktreeOutsideStorageRoot
	}
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	physical, err := s.dirs.ResolveWorkingDirectory(path)
	if err != nil {
		return false, err
	}
	if physical != path || !workspace.IsStrictlyInside(physical, s.options.StorageRoot) {
		return false, workspace.ErrWorktreeOutsideStorageRoot
	}
	return true, nil
}

// verifyLiveRemovalTarget proves the occupied path belongs to the project and has no nested checkout.
func (s *Service) verifyLiveRemovalTarget(ctx context.Context, p workspace.Project, path string) error {
	observed, err := s.git.InspectCheckout(ctx, path, p.GitCommonDir)
	if err != nil {
		return err
	}
	if observed.Root != path || !observed.IsLinked || observed.GitCommonDir.OrEmpty() != p.GitCommonDir.OrEmpty() {
		return workspace.ErrWorktreeNotFound
	}
	return s.git.FindNestedCheckout(ctx, path)
}

// checkNestedPaths checks Git's inventory and all checkout reservations, including other projects.
func checkNestedPaths(path string, entries []workspace.LinkedWorktreeEntry, registered []string) error {
	for _, entry := range entries {
		if workspace.IsStrictlyInside(entry.Path, path) {
			return &NestedCheckoutError{Path: entry.Path}
		}
	}
	for _, entry := range registered {
		if workspace.IsStrictlyInside(entry, path) {
			return &NestedCheckoutError{Path: entry}
		}
	}
	return nil
}

// deleteRemovedBranch rechecks occupancy after SQLite commit before trying atomic CAS.
func (s *Service) deleteRemovedBranch(ctx context.Context, p workspace.Project, req RemoveRequest) error {
	availability, err := s.git.BranchAvailability(ctx, p.GitCommonDir.OrEmpty(), req.DeleteBranchName)
	if err != nil {
		return err
	}
	if availability.Occupied {
		return fmt.Errorf("%w: %q", workspace.ErrWorktreeBranchProtected, req.DeleteBranchName)
	}
	return s.git.DeleteBranchCAS(ctx, p.RootPath, req.DeleteBranchName, req.ExpectedBranchOID)
}

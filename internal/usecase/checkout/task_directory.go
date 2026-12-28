package checkout

import (
	"context"
	"errors"
	"io/fs"
	"syscall"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// TaskExists checks whether a task is visible independently of its directory.
func (s *Service) TaskExists(ctx context.Context, id string) (bool, error) {
	_, err := s.repo.RegisteredTaskCheckout(ctx, id)
	if errors.Is(err, chat.ErrUnknown) {
		return false, nil
	}
	return err == nil, err
}

// ResolveTaskDirectory identifies the task's verified registered directory.
func (s *Service) ResolveTaskDirectory(ctx context.Context, id string) (string, error) {
	return s.resolveTaskDirectory(ctx, id, mo.None[string]())
}

// VerifyTaskTerminalDirectory checks the registered root and any selected member identity.
func (s *Service) VerifyTaskTerminalDirectory(
	ctx context.Context,
	id string,
	common mo.Option[string],
) (string, error) {
	return s.resolveTaskDirectory(ctx, id, common)
}

// resolveTaskDirectory applies shared root policy before checking an optional member identity.
func (s *Service) resolveTaskDirectory(ctx context.Context, id string, common mo.Option[string]) (string, error) {
	checkout, err := s.recordedTaskDirectory(ctx, id)
	if err != nil {
		return "", err
	}
	physical, err := s.verifyRecordedDirectory(checkout.PhysicalCWD, checkout.Removed)
	if err != nil {
		return "", err
	}
	if worktreeID, bound := checkout.WorktreeID.Get(); bound {
		if originErr := s.verifyBoundTask(ctx, checkout.ProjectKey, worktreeID, physical, common); originErr != nil {
			return "", checkoutDirectoryError(originErr)
		}
	} else if identityErr := s.verifySessionGitIdentity(ctx, physical, common); identityErr != nil {
		return "", identityErr
	}
	return physical, nil
}

// verifyBoundTask admits an exact working directory inside the recorded linked checkout.
func (s *Service) verifyBoundTask(
	ctx context.Context,
	key, worktreeID, physical string,
	common mo.Option[string],
) error {
	w, err := s.repo.GetWorktree(ctx, worktreeID)
	if err != nil {
		return err
	}
	if readyErr := w.CheckReadyForProject(key); readyErr != nil {
		return readyErr
	}
	if physical != w.Path && !workspace.IsStrictlyInside(physical, w.Path) {
		return workspace.ErrWorktreeNotFound
	}
	p, err := s.repo.GetProject(ctx, key)
	if err != nil {
		return err
	}
	info, err := s.git.InspectCheckout(ctx, physical)
	if err != nil {
		return err
	}
	if !info.MatchesLinked(w.Path, p.GitCommonDir) {
		return workspace.ErrWorktreeRemoved
	}
	return matchSessionGitIdentity(info, common)
}

// TaskTerminalScope returns the task's recorded working directory without looking at the filesystem.
func (s *Service) TaskTerminalScope(ctx context.Context, id string) (string, error) {
	checkout, err := s.recordedTaskDirectory(ctx, id)
	return checkout.PhysicalCWD, err
}

// VerifySessionDirectory verifies the selected member's current path and recorded repository identity.
func (s *Service) VerifySessionDirectory(ctx context.Context, cwd string, common mo.Option[string]) (string, error) {
	physical, err := s.verifyRecordedDirectory(cwd, false)
	if err != nil {
		return "", err
	}
	if identityErr := s.verifySessionGitIdentity(ctx, physical, common); identityErr != nil {
		return "", identityErr
	}
	return physical, nil
}

// verifySessionGitIdentity inspects a canonical directory only when a member recorded its Git identity.
func (s *Service) verifySessionGitIdentity(ctx context.Context, physical string, common mo.Option[string]) error {
	if common.IsNone() {
		return nil
	}
	checkout, err := s.git.InspectCheckout(ctx, physical)
	if err != nil {
		return checkoutDirectoryError(err)
	}
	return matchSessionGitIdentity(checkout, common)
}

// matchSessionGitIdentity checks a selected member's additional constraint on an observed checkout.
func matchSessionGitIdentity(checkout workspace.CheckoutInfo, common mo.Option[string]) error {
	if common.IsSome() && (checkout.MissingOnDisk || checkout.GitCommonDir != common) {
		return web.ErrBrowserStaleCheckout
	}
	return nil
}

// recordedTaskDirectory translates lookup errors shared by the root browser and terminal scope.
func (s *Service) recordedTaskDirectory(ctx context.Context, id string) (TaskCheckout, error) {
	checkout, err := s.repo.RegisteredTaskCheckout(ctx, id)
	switch {
	case errors.Is(err, chat.ErrUnknown):
		return TaskCheckout{}, web.ErrUnknownTask
	case err != nil:
		return TaskCheckout{}, err
	case checkout.PhysicalCWD == "":
		return TaskCheckout{}, web.ErrBrowserNoWorkingDirectory
	default:
		return checkout, nil
	}
}

// verifyRecordedDirectory applies canonical host policy before checkout identity checks.
func (s *Service) verifyRecordedDirectory(cwd string, removed bool) (string, error) {
	if cwd == "" {
		return "", web.ErrBrowserNoWorkingDirectory
	}
	physical, err := s.dirs.ResolveWorkingDirectory(cwd)
	switch {
	case errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return "", checkoutDirectoryError(err)
	case removed:
		return "", errors.Join(web.ErrBrowserMissingDirectory, err)
	case err != nil:
		return "", checkoutDirectoryError(err)
	case physical != cwd:
		return "", web.ErrBrowserStaleCheckout
	default:
		return physical, nil
	}
}

// checkoutDirectoryError preserves the cause of an unavailable or protected directory.
func checkoutDirectoryError(err error) error {
	switch {
	case errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return errors.Join(web.ErrBrowserProtectedPath, err)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR), errors.Is(err, workspace.ErrWorktreeRemoved),
		errors.Is(err, workspace.ErrWorktreeNotFound), errors.Is(err, workspace.ErrWorktreeBusy):
		return errors.Join(web.ErrBrowserMissingDirectory, err)
	default:
		return err
	}
}

// ResolveCheckoutBinding finds the recorded base of the selected live checkout.
func (s *Service) ResolveCheckoutBinding(
	ctx context.Context, checkout workspace.CheckoutInfo,
) (projectKey, worktreeBaseRef mo.Option[string], err error) {
	if checkout.Root == "" || checkout.MissingOnDisk || checkout.Bare {
		return mo.None[string](), mo.None[string](), nil
	}
	key := projectid.Key(checkout.GitCommonDir.OrEmpty(), checkout.Root)
	projectKey = mo.Some(key)
	if !checkout.IsLinked {
		return projectKey, mo.None[string](), nil
	}
	project, err := s.repo.GetProject(ctx, key)
	if errors.Is(err, workspace.ErrProjectNotFound) {
		return projectKey, mo.None[string](), nil
	}
	if err != nil {
		return projectKey, mo.None[string](), err
	}
	trees, err := s.repo.ListProjectWorktrees(ctx, key)
	if err != nil {
		return projectKey, mo.None[string](), err
	}
	// Passing no durable ID makes the live root and Git metadata the sole match criteria.
	binding := workspace.NewCheckoutIndex(trees).Associate(project, checkout.Root, mo.None[string](), checkout)
	return projectKey, binding.Tree.OrEmpty().BaseRef, nil
}

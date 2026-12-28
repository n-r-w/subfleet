package workspace

import (
	"context"
	"errors"
	"io/fs"
	"syscall"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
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
		w, lookupErr := s.readyWorktree(ctx, checkout.ProjectKey, worktreeID)
		if lookupErr != nil {
			return "", taskDirectoryError(lookupErr)
		}
		if originErr := s.validateWorktreeOrigin(ctx, w, physical, common); originErr != nil {
			return "", taskDirectoryError(originErr)
		}
	} else if identityErr := s.verifySessionGitIdentity(ctx, physical, common); identityErr != nil {
		return "", identityErr
	}
	return physical, nil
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
		return taskDirectoryError(err)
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
	case errors.Is(err, ErrWorkingDirectoryProtected):
		return "", errors.Join(web.ErrBrowserProtectedPath, err)
	case removed:
		return "", errors.Join(web.ErrBrowserMissingDirectory, err)
	case err != nil:
		return "", taskDirectoryError(err)
	case physical != cwd:
		return "", web.ErrBrowserStaleCheckout
	default:
		return physical, nil
	}
}

// taskDirectoryError preserves the cause of an unavailable or protected directory.
func taskDirectoryError(err error) error {
	switch {
	case errors.Is(err, ErrWorkingDirectoryProtected):
		return errors.Join(web.ErrBrowserProtectedPath, err)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR), errors.Is(err, workspace.ErrWorktreeRemoved),
		errors.Is(err, workspace.ErrWorktreeNotFound), errors.Is(err, workspace.ErrWorktreeBusy):
		return errors.Join(web.ErrBrowserMissingDirectory, err)
	default:
		return err
	}
}

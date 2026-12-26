package workspace

import (
	"context"
	"errors"
	"io/fs"
	"syscall"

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
	checkout, err := s.repo.RegisteredTaskCheckout(ctx, id)
	if errors.Is(err, chat.ErrUnknown) {
		return "", web.ErrUnknownTask
	}
	if err != nil {
		return "", err
	}
	if checkout.PhysicalCWD == "" {
		return "", web.ErrBrowserNoWorkingDirectory
	}
	// Verify host policy and canonical spelling before inspecting checkout identity.
	physical, err := s.dirs.ResolveWorkingDirectory(checkout.PhysicalCWD)
	switch {
	case errors.Is(err, ErrWorkingDirectoryProtected):
		return "", errors.Join(web.ErrBrowserProtectedPath, err)
	case checkout.Removed:
		return "", errors.Join(web.ErrBrowserMissingDirectory, err)
	case err != nil:
		return "", taskDirectoryError(err)
	case physical != checkout.PhysicalCWD:
		return "", web.ErrBrowserStaleCheckout
	}
	if worktreeID, bound := checkout.WorktreeID.Get(); bound {
		w, lookupErr := s.readyWorktree(ctx, checkout.ProjectKey, worktreeID)
		if lookupErr != nil {
			return "", taskDirectoryError(lookupErr)
		}
		if originErr := s.validateWorktreeOrigin(ctx, w, physical); originErr != nil {
			return "", taskDirectoryError(originErr)
		}
	}
	return checkout.PhysicalCWD, nil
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

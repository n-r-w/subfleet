package filebrowser

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Service coordinates browser operations around a verified task origin.
type Service struct {
	tasks TaskWorkspaces
	files BrowserFS
}

var (
	_ web.FileBrowserUsecase      = (*Service)(nil)
	_ webfile.BrowserPathResolver = (*Service)(nil)
)

// New supplies the registered task and filesystem ports.
func New(tasks TaskWorkspaces, files BrowserFS) *Service {
	return &Service{
		tasks: tasks,
		files: files,
	}
}

// ResolveProjectFile verifies a task's base and admits a file within it.
func (s *Service) ResolveProjectFile(ctx context.Context, taskID, relPath string) (string, error) {
	root, err := s.tasks.ResolveTaskDirectory(ctx, taskID)
	if err != nil {
		return "", err
	}
	path, err := s.files.ValidateProjectFile(ctx, root, relPath)
	return path, admissionError(err)
}

// ResolveHostFile confirms attribution to an existing task without requiring its checkout.
func (s *Service) ResolveHostFile(ctx context.Context, taskID, hostPath string) (string, error) {
	exists, err := s.tasks.TaskExists(ctx, taskID)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", web.ErrUnknownTask
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	path, err := s.files.ResolveHostPath(hostPath)
	if err != nil {
		return "", admissionError(err)
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", web.ErrBrowserInvalidInput
	}
	return path, nil
}

// admissionError translates filesystem failures to the grant admission contract.
func admissionError(err error) error {
	switch {
	case errors.Is(err, ErrInvalidPath):
		return errors.Join(web.ErrBrowserInvalidInput, err)
	case errors.Is(err, ErrProtected):
		return errors.Join(webfile.ErrDenied, err)
	case errors.Is(err, ErrNotRegular), errors.Is(err, ErrNotDirectory):
		return errors.Join(webfile.ErrNonRegular, err)
	default:
		return err
	}
}

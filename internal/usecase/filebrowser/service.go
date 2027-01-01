package filebrowser

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Service coordinates browser operations around a verified directory or host path.
type Service struct {
	checkouts Workspaces
	files     BrowserFS
}

// The browser serves Workbench listings and admits browser-selected paths for file grants.
var (
	_ web.FileDecorationsUsecase  = (*Service)(nil)
	_ web.FileBrowserUsecase      = (*Service)(nil)
	_ webfile.BrowserPathResolver = (*Service)(nil)
)

// New supplies the checkout and filesystem ports.
func New(checkouts Workspaces, files BrowserFS) *Service {
	return &Service{
		checkouts: checkouts,
		files:     files,
	}
}

// checkoutDirectory verifies the selected task or registered project checkout.
func (s *Service) checkoutDirectory(ctx context.Context, owner webfile.BrowserOpenOwner) (string, error) {
	if owner.Kind == webfile.BrowserOwnerProject {
		return s.checkouts.ResolveProjectCheckoutDirectory(ctx, owner.OwnerID, owner.WorktreeID, owner.WorktreePath)
	}
	return s.checkouts.ResolveTaskCheckoutDirectory(ctx, owner.OwnerID, owner.SessionID, owner.WorktreePath)
}

// ResolveProjectFile verifies the owner's base and admits a file within it.
func (s *Service) ResolveProjectFile(
	ctx context.Context,
	owner webfile.BrowserOpenOwner,
	relPath string,
) (webfile.ResolvedProjectFile, error) {
	root, err := s.checkoutDirectory(ctx, owner)
	if err != nil {
		return webfile.ResolvedProjectFile{}, err
	}
	path, err := s.files.ValidateProjectFile(ctx, root, relPath)
	if err != nil {
		return webfile.ResolvedProjectFile{
			Root: root,
			Path: "",
		}, admissionError(err)
	}
	return webfile.ResolvedProjectFile{
		Root: root,
		Path: path,
	}, nil
}

// ResolveHostFile confirms attribution without requiring the owner's checkout on disk.
func (s *Service) ResolveHostFile(
	ctx context.Context,
	owner webfile.BrowserOpenOwner,
	hostPath string,
) (string, error) {
	if err := s.verifyHostOwner(ctx, owner); err != nil {
		return "", err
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

// verifyHostOwner requires the declared owner without looking up any checkout.
func (s *Service) verifyHostOwner(ctx context.Context, owner webfile.BrowserOpenOwner) error {
	if owner.Kind == webfile.BrowserOwnerProject {
		exists, err := s.checkouts.ProjectExists(ctx, owner.OwnerID)
		if err == nil && !exists {
			return web.ErrUnknownProject
		}
		return err
	}
	exists, err := s.checkouts.TaskExists(ctx, owner.OwnerID)
	if err == nil && !exists {
		return web.ErrUnknownTask
	}
	return err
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

package webfile

import (
	"context"
	"errors"
	"io/fs"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// OpenBrowserFile issues a grant attributed to the declared owner and inspects the selected file.
func (s *Service) OpenBrowserFile(ctx context.Context, req web.OpenBrowserFileRequest) (web.FileInspectView, error) {
	owner := NewBrowserOpenOwner(req.Target)
	var path string
	var err error
	switch req.Scope {
	case web.OpenFileProject:
		path, err = s.resolver.ResolveProjectFile(ctx, owner, req.Path)
	case web.OpenFileHost:
		path, err = s.resolver.ResolveHostFile(ctx, owner, req.Path)
	default:
		return web.FileInspectView{}, web.ErrBrowserInvalidInput
	}
	if err != nil {
		return web.FileInspectView{}, browserAdmissionError(err)
	}
	checkoutID, relativePath := "", ""
	if req.Scope == web.OpenFileProject && owner.WorktreeID.IsSome() {
		checkoutID, relativePath = owner.WorktreeID.OrEmpty(), req.Path
	}
	token := s.issueGrant(grantKey{
		origin:       owner.origin(),
		path:         path,
		checkoutID:   checkoutID,
		relativePath: relativePath,
	})
	return s.InspectFile(ctx, token)
}

// browserAdmissionError maps path errors before granting access to the selected file.
func browserAdmissionError(err error) error {
	switch {
	case errors.Is(err, ErrDenied), errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return web.ErrFileGrantInvalid
	case errors.Is(err, workspace.ErrMissingWorkingDirectory):
		return err
	case errors.Is(err, ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return errors.Join(web.ErrFileNotFound, err)
	case errors.Is(err, ErrPermission), errors.Is(err, fs.ErrPermission):
		return errors.Join(web.ErrFilePermissionDenied, err)
	case errors.Is(err, ErrNonRegular):
		return errors.Join(web.ErrFileNonRegular, err)
	default:
		return err
	}
}

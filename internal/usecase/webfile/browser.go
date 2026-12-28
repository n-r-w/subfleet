package webfile

import (
	"context"
	"errors"
	"io/fs"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// OpenBrowserFile issues a grant attributed to the declared owner and inspects the selected file.
func (s *Service) OpenBrowserFile(ctx context.Context, req web.OpenBrowserFileRequest) (web.FileInspectView, error) {
	origin := req.Target.Origin()
	owner := BrowserOpenOwner{
		OriginKind: origin.Kind,
		OwnerID:    origin.ID,
		WorktreeID: req.Target.WorktreeID,
	}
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
	token := s.IssueGrant(origin, path)
	return s.InspectFile(ctx, token)
}

// browserAdmissionError maps path errors before granting access to the selected file.
func browserAdmissionError(err error) error {
	switch {
	case errors.Is(err, ErrDenied), errors.Is(err, web.ErrBrowserProtectedPath):
		return web.ErrFileGrantInvalid
	case errors.Is(err, web.ErrBrowserMissingDirectory):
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

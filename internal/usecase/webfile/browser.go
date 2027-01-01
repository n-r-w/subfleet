package webfile

import (
	"context"
	"errors"
	"io/fs"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// OpenBrowserFile issues a grant attributed to the declared owner and inspects the selected file.
func (s *Service) OpenBrowserFile(ctx context.Context, req web.OpenBrowserFileRequest) (web.FileInspectView, error) {
	owner := NewBrowserOpenOwner(req.Target)
	var key grantKey
	switch req.Scope {
	case web.OpenFileProject:
		resolved, err := s.resolver.ResolveProjectFile(ctx, owner, req.Path)
		if err != nil {
			return web.FileInspectView{}, browserAdmissionError(err)
		}
		key = grantKey{
			origin:       owner.origin(),
			sessionID:    owner.SessionID,
			admission:    grantAdmissionProject,
			path:         resolved.Path,
			root:         resolved.Root,
			checkoutID:   owner.WorktreeID.OrEmpty(),
			isReadOnly:   false,
			worktreePath: owner.WorktreePath,
			relativePath: req.Path,
		}
	case web.OpenFileHost:
		path, err := s.resolver.ResolveHostFile(ctx, owner, req.Path)
		if err != nil {
			return web.FileInspectView{}, browserAdmissionError(err)
		}
		key = grantKey{
			origin:       owner.origin(),
			sessionID:    mo.None[string](),
			admission:    grantAdmissionHost,
			path:         path,
			root:         "",
			checkoutID:   "",
			isReadOnly:   false,
			worktreePath: mo.None[string](),
			relativePath: "",
		}
	default:
		return web.FileInspectView{}, web.ErrBrowserInvalidInput
	}
	token := s.issueGrant(key)
	return s.InspectFile(ctx, token)
}

// verifyProjectGrant requires fresh browser admission at the original root and path.
func (s *Service) verifyProjectGrant(ctx context.Context, key grantKey) error {
	resolved, err := s.resolver.ResolveProjectFile(ctx, key.browserOwner(), key.relativePath)
	// A failed checkout lookup never returns a verified root, unlike a missing leaf.
	if resolved.Root == key.root && errors.Is(err, fs.ErrNotExist) &&
		!errors.Is(err, workspace.ErrMissingWorkingDirectory) {
		return errors.Join(ErrNotFound, err)
	}
	if err != nil {
		return err
	}
	if resolved.Root != key.root || (!key.readOnly() && resolved.Path != key.path) {
		return workspace.ErrStaleCheckout
	}
	return nil
}

// browserAdmissionError maps path errors before granting access to the selected file.
func browserAdmissionError(err error) error {
	switch {
	case errors.Is(err, ErrDenied), errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return errors.Join(web.ErrFileProtectedPath, err)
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

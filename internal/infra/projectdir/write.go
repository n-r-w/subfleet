package projectdir

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"syscall"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// WriteProjectFile rejects symlinks, validates target eligibility and expectedHash,
// and atomically replaces relPath under root through the shared hostfile commit primitive.
func (s *Browser) WriteProjectFile(
	ctx context.Context,
	root, relPath string,
	content []byte,
	expectedHash string,
	policy webfile.WriteTargetPolicy,
) (_ webfile.WriteOutcome, err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return webfile.WriteOutcome{}, ctxErr
	}
	if !validProjectPath(relPath) {
		return webfile.WriteOutcome{}, webfile.ErrInvalidPath
	}
	dir, err := s.openProject(root)
	if err != nil {
		return webfile.WriteOutcome{}, projectWriteError(err)
	}
	defer func() { err = errors.Join(err, dir.root.Close()) }()

	info, err := dir.stat(relPath)
	if err != nil {
		return webfile.WriteOutcome{}, projectWriteError(err)
	}
	if !info.Mode().IsRegular() {
		return webfile.WriteOutcome{}, webfile.ErrNonRegular
	}
	resolvedPath := filepath.Join(root, filepath.FromSlash(relPath))

	return s.files.ReplaceInRoot(ctx, hostfile.ReplaceRequest{
		Root:                dir.root,
		RelPath:             relPath,
		InitialResolvedPath: resolvedPath,
		InitialPerm:         info.Mode().Perm(),
		InitialSize:         info.Size(),
		Content:             content,
		ExpectedHash:        expectedHash,
		Policy:              policy,
		Reverify: func() (hostfile.VerifiedTarget, error) {
			currentInfo, statErr := dir.stat(relPath)
			if statErr != nil {
				return hostfile.VerifiedTarget{}, projectWriteError(statErr)
			}
			return hostfile.VerifiedTarget{
				RelPath:      relPath,
				Info:         currentInfo,
				ResolvedPath: resolvedPath,
				MovedDir:     false,
			}, nil
		},
		MapError: projectWriteError,
	})
}

// projectWriteError maps project browser and OS errors into webfile write sentinels while retaining raw causes.
func projectWriteError(err error) error {
	var kind error
	switch {
	case errors.Is(err, filebrowser.ErrProtected), errors.Is(err, webfile.ErrDenied):
		kind = webfile.ErrDenied
	case errors.Is(err, filebrowser.ErrInvalidPath), errors.Is(err, webfile.ErrInvalidPath):
		kind = webfile.ErrInvalidPath
	case errors.Is(err, filebrowser.ErrNotRegular),
		errors.Is(err, filebrowser.ErrNotDirectory),
		errors.Is(err, webfile.ErrNonRegular),
		errors.Is(err, syscall.ELOOP),
		errors.Is(err, syscall.ENXIO),
		errors.Is(err, syscall.EOPNOTSUPP):
		kind = webfile.ErrNonRegular
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		kind = webfile.ErrNotFound
	case errors.Is(err, fs.ErrPermission):
		kind = webfile.ErrPermission
	default:
		return err
	}
	const failureFormat = "%w: %w"
	return fmt.Errorf(failureFormat, kind, err)
}

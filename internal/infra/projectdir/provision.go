package projectdir

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// privateDirectoryMode limits access to newly created managed checkout parents.
const privateDirectoryMode = 0o700

// CreateProjectDirectory publishes a prepared directory without replacing an existing entry.
func (s *Service) CreateProjectDirectory(ctx context.Context, path string, prepare func(string) error) (err error) {
	if exists, statErr := s.PathExistsNoFollow(path); statErr != nil {
		return statErr
	} else if exists {
		return &os.PathError{
			Op:   "mkdir",
			Path: path,
			Err:  fs.ErrExist,
		}
	}
	const stagingPrefix = ".subfleet-project-"
	stage, err := os.MkdirTemp(filepath.Dir(path), stagingPrefix)
	if err != nil {
		return err
	}
	// Only the private sibling is ours to clean up. A competing writer may own path.
	defer func() {
		if err != nil {
			if cleanupErr := os.RemoveAll(stage); cleanupErr != nil {
				err = errors.Join(err, workspace.ErrProjectCleanup, cleanupErr)
			}
		}
	}()
	if prepareErr := prepare(stage); prepareErr != nil {
		return prepareErr
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return cancelErr
	}
	if publishErr := publishDirectory(stage, path); publishErr != nil {
		return &os.LinkError{
			Op:  "rename",
			Old: stage,
			New: path,
			Err: publishErr,
		}
	}
	return nil
}

// EnsurePrivateDirectory creates missing components with private permissions.
func (*Service) EnsurePrivateDirectory(path string) error {
	return os.MkdirAll(path, privateDirectoryMode)
}

// PathExistsNoFollow reports whether the final component exists, even if it is a dangling symlink.
func (*Service) PathExistsNoFollow(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

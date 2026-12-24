package projectdir

import (
	"errors"
	"io/fs"
	"os"
)

// privateDirectoryMode limits access to newly created managed checkout parents.
const privateDirectoryMode = 0o700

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

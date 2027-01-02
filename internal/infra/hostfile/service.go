// Package hostfile resolves physical host paths and safely opens regular files.
package hostfile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Service coordinates host reads and atomic replacements.
type Service struct {
	writeMu sync.Mutex // Serializes final hash verification and atomic replacement across all write scopes.
}

var (
	_ webfile.HostFileReader = (*Service)(nil)
	_ webfile.HostFileWriter = (*Service)(nil)
)

// New creates a host file service with a shared write lock.
func New() *Service {
	return &Service{}
}

// IsRegular applies the same path and symlink checks as Open without opening the file.
func (s *Service) IsRegular(path string) bool {
	_, info, err := s.ResolvePath(path)
	return err == nil && info.Mode().IsRegular()
}

// Open never follows a swapped final symlink or waits for a FIFO writer.
func (s *Service) Open(ctx context.Context, path string) (webfile.HostFile, error) {
	if err := ctx.Err(); err != nil {
		return webfile.HostFile{}, err
	}
	resolved, info, err := s.ResolvePath(path)
	if err != nil {
		return webfile.HostFile{}, err
	}
	if !info.Mode().IsRegular() {
		return webfile.HostFile{}, webfile.ErrNonRegular
	}
	return openNoFollow(resolved)
}

// openNoFollow opens a resolved path without following a replacement leaf or blocking on a FIFO.
func openNoFollow(resolved string) (webfile.HostFile, error) {
	const flags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	//nolint:gosec // G304: explicit host file access; no-follow open and descriptor check below.
	f, err := os.OpenFile(resolved, flags, 0)
	if err != nil {
		return webfile.HostFile{}, hostError(err)
	}
	info, err := f.Stat()
	if err != nil {
		return webfile.HostFile{}, errors.Join(hostError(err), f.Close())
	}
	if !info.Mode().IsRegular() {
		return webfile.HostFile{}, errors.Join(webfile.ErrNonRegular, f.Close())
	}
	return webfile.HostFile{
		Path:    resolved,
		Size:    info.Size(),
		Content: f,
	}, nil
}

// ResolvePath returns the physical path and metadata for an absolute host path.
func (s *Service) ResolvePath(raw string) (physical string, metadata os.FileInfo, err error) {
	if !filepath.IsAbs(raw) || strings.IndexByte(raw, 0) >= 0 {
		return "", nil, webfile.ErrInvalidPath
	}

	// Let the OS enforce directory components (including a trailing slash)
	// and report symlink loops before EvalSymlinks normalizes the path.
	info, err := os.Stat(raw)
	if err != nil {
		return "", nil, hostError(err)
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", nil, hostError(err)
	}
	return resolved, info, nil
}

// hostError wraps OS filesystem errors with domain sentinel causes while preserving the original error.
func hostError(err error) error {
	var kind error
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		kind = webfile.ErrNotFound
	case errors.Is(err, os.ErrPermission):
		kind = webfile.ErrPermission
	case errors.Is(err, syscall.ENXIO), errors.Is(err, syscall.EOPNOTSUPP):
		kind = webfile.ErrNonRegular
	default:
		return err
	}
	const hostFailure = "%w: %w"
	return fmt.Errorf(hostFailure, kind, err)
}

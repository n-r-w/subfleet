// Package hostfile opens regular host files subject to injected path policies.
package hostfile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// maxSymlinkHops bounds symlink redirection depth during path resolution.
const maxSymlinkHops = 40

// PathDenier evaluates a clean absolute path without filesystem access.
type PathDenier func(path string) bool

// Service enforces the same policy during projection and at open time.
type Service struct{ deniers []PathDenier }

var _ webfile.HostFileReader = (*Service)(nil)

// New combines independent denial policies.
func New(deniers ...PathDenier) *Service { return &Service{deniers: deniers} }

// IsRegular applies the same path and symlink checks as Open without opening the file.
func (s *Service) IsRegular(path string) bool {
	_, err := s.resolve(filepath.Clean(path), 0)
	return err == nil
}

// IsDenied checks the lexical path only.
func (s *Service) IsDenied(path string) bool {
	path = filepath.Clean(path)
	for _, deny := range s.deniers {
		if deny(path) {
			return true
		}
	}
	return false
}

// Open never follows a swapped final symlink or waits for a FIFO writer.
func (s *Service) Open(ctx context.Context, path string) (webfile.HostFile, error) {
	if err := ctx.Err(); err != nil {
		return webfile.HostFile{}, err
	}
	resolved, err := s.resolve(filepath.Clean(path), 0)
	if err != nil {
		return webfile.HostFile{}, err
	}
	const flags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	//nolint:gosec // G304: grant path checked before each symlink hop and after resolution.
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

// Check the complete candidate before any probe, not just its prefix: a protected
// directory may contain explicitly allowed subtrees. EvalSymlinks would Lstat
// a denied target before returning it to the caller.
func (s *Service) resolve(path string, hops int) (string, error) {
	if hops > maxSymlinkHops || !filepath.IsAbs(path) || s.IsDenied(path) {
		return "", webfile.ErrDenied
	}
	prefix := "/"
	remaining := strings.TrimPrefix(path, prefix)
	for {
		component, rest, more := strings.Cut(remaining, "/")
		prefix = filepath.Join(prefix, component)
		info, err := os.Lstat(prefix)
		if err != nil {
			return "", hostError(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, readErr := os.Readlink(prefix)
			if readErr != nil {
				return "", hostError(readErr)
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(prefix), target)
			}
			return s.resolve(filepath.Join(target, rest), hops+1)
		}
		if !more {
			if s.IsDenied(prefix) {
				return "", webfile.ErrDenied
			}
			if !info.Mode().IsRegular() {
				return "", webfile.ErrNonRegular
			}
			return prefix, nil
		}
		remaining = rest
	}
}

// hostError wraps OS filesystem errors with domain sentinel causes while preserving the original error.
func hostError(err error) error {
	var kind error
	switch {
	case errors.Is(err, syscall.ELOOP):
		kind = webfile.ErrDenied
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

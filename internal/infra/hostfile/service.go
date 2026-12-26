// Package hostfile resolves host paths and opens regular files subject to injected path policies.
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
	_, info, err := s.ResolvePath(path)
	return err == nil && info.Mode().IsRegular()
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
	resolved, info, err := s.ResolvePath(path)
	if err != nil {
		return webfile.HostFile{}, err
	}
	if !info.Mode().IsRegular() {
		return webfile.HostFile{}, webfile.ErrNonRegular
	}
	const flags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	//nolint:gosec // G304: grant path checked before each symlink hop and after resolution.
	f, err := os.OpenFile(resolved, flags, 0)
	if err != nil {
		return webfile.HostFile{}, hostError(err)
	}
	info, err = f.Stat()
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

// ResolvePath returns the policy-checked physical path and its filesystem metadata.
func (s *Service) ResolvePath(raw string) (string, os.FileInfo, error) {
	const root = "/"
	if !filepath.IsAbs(raw) {
		return "", nil, webfile.ErrDenied
	}
	resolved, remaining := root, strings.TrimPrefix(raw, root)
	var info os.FileInfo
	for hops := 0; remaining != ""; {
		pending := remaining
		component, rest, more := strings.Cut(pending, root)
		remaining = rest
		switch component {
		case "", ".":
			continue
		case "..":
			resolved, info = filepath.Dir(resolved), nil
			continue
		}

		// Check the full candidate, not its prefix: denied parents may contain allowed subtrees.
		if s.IsDenied(filepath.Join(resolved, pending)) {
			return "", nil, webfile.ErrDenied
		}
		next := filepath.Join(resolved, component)
		parentNext := startsWithParent(rest)
		// The cleaned candidate drops a component immediately followed by dot-dot.
		if parentNext && s.IsDenied(next) {
			return "", nil, webfile.ErrDenied
		}
		entry, err := os.Lstat(next)
		if err != nil {
			return "", nil, hostError(err)
		}
		if entry.Mode()&os.ModeSymlink == 0 {
			if more && !entry.IsDir() {
				return "", nil, hostError(&os.PathError{Op: "lstat", Path: next, Err: syscall.ENOTDIR})
			}
			resolved, info = next, entry
			continue
		}

		hops++
		if hops > maxSymlinkHops {
			return "", nil, webfile.ErrDenied
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", nil, hostError(err)
		}
		if filepath.IsAbs(target) {
			resolved, target = root, strings.TrimPrefix(target, root)
		}
		// A following dot-dot can hide the target from the full-candidate policy check.
		if parentNext && s.IsDenied(filepath.Join(resolved, target)) {
			return "", nil, webfile.ErrDenied
		}
		remaining, info = target, nil
		if more {
			remaining += root + rest
		}
	}

	if s.IsDenied(resolved) {
		return "", nil, webfile.ErrDenied
	}
	if info == nil {
		// Root and paths ending in dot-dot may not have retained metadata.
		var err error
		info, err = os.Lstat(resolved)
		if err != nil {
			return "", nil, hostError(err)
		}
	}
	return resolved, info, nil
}

// startsWithParent reports whether the first effective component is dot-dot.
func startsWithParent(path string) bool {
	for component := range strings.SplitSeq(path, "/") {
		if component != "" && component != "." {
			return component == ".."
		}
	}
	return false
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

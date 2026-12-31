// Package hostfile resolves host paths and opens regular files subject to injected path policies.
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

// maxSymlinkHops bounds symlink redirection depth during path resolution.
const maxSymlinkHops = 40

// PathDenier evaluates a clean absolute path without filesystem access.
type PathDenier func(path string) bool

// Service enforces the same policy during projection and at open time.
type Service struct {
	deniers []PathDenier // Lexical path denial policies checked before filesystem access.
	writeMu sync.Mutex   // Serializes final hash verification and atomic replacement across all write scopes.
}

var (
	_ webfile.HostFileReader = (*Service)(nil)
	_ webfile.HostFileWriter = (*Service)(nil)
)

// New combines independent denial policies.
func New(deniers ...PathDenier) *Service {
	return &Service{
		deniers: deniers,
		writeMu: sync.Mutex{},
	}
}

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

// IsProtected reports whether host policy rejected a path resolution.
func IsProtected(err error) bool { return errors.Is(err, webfile.ErrDenied) }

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

// ResolvePath returns the policy-checked physical path and its filesystem metadata.
func (s *Service) ResolvePath(raw string) (physical string, metadata os.FileInfo, err error) {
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

		next := filepath.Join(resolved, component)
		entry, probeErr := s.inspectHop(filepath.Join(resolved, pending), next)
		if probeErr != nil {
			return "", nil, probeErr
		}
		if entry.Mode()&os.ModeSymlink == 0 {
			if more && !entry.IsDir() {
				return "", nil, hostError(&os.PathError{
					Op:   "lstat",
					Path: next,
					Err:  syscall.ENOTDIR,
				})
			}
			resolved, info = next, entry
			continue
		}

		hops++
		if hops > maxSymlinkHops {
			return "", nil, webfile.ErrDenied
		}
		target, linkErr := os.Readlink(next)
		if linkErr != nil {
			return "", nil, hostError(linkErr)
		}
		if filepath.IsAbs(target) {
			resolved, target = root, strings.TrimPrefix(target, root)
		}
		remaining, info = target, nil
		if more {
			remaining += root + rest
		}
		// A traversal that leaves the rewritten target must not hide a denied hop.
		targetPath := filepath.Join(resolved, target)
		if s.deniesDetour(filepath.Join(resolved, remaining), targetPath) {
			return "", nil, webfile.ErrDenied
		}
	}

	return s.finishPath(resolved, info)
}

// inspectHop checks the full candidate and any detour it hides before accessing a component.
func (s *Service) inspectHop(candidate, hop string) (os.FileInfo, error) {
	// Denied parents may contain allowed subtrees, so do not deny prefixes indiscriminately.
	if s.IsDenied(candidate) || s.deniesDetour(candidate, hop) {
		return nil, webfile.ErrDenied
	}
	info, err := os.Lstat(hop)
	return info, hostError(err)
}

// finishPath checks the final destination and obtains metadata if traversal did not retain it.
func (s *Service) finishPath(resolved string, info os.FileInfo) (physical string, metadata os.FileInfo, err error) {
	if s.IsDenied(resolved) {
		return "", nil, webfile.ErrDenied
	}
	if info == nil {
		// Root and paths ending in dot-dot may not have retained metadata.
		var statErr error
		info, statErr = os.Lstat(resolved)
		if statErr != nil {
			return "", nil, hostError(statErr)
		}
	}
	return resolved, info, nil
}

// deniesDetour checks a hop separately when later parent segments leave its subtree.
func (s *Service) deniesDetour(candidate, hop string) bool {
	return candidate != hop && !strings.HasPrefix(candidate, strings.TrimSuffix(hop, "/")+"/") && s.IsDenied(hop)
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

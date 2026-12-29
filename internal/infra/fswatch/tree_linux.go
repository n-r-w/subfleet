package fswatch

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// dirPage bounds the number of directory entries read at once.
const dirPage = 128

// readDirOp labels enumeration errors.
const readDirOp = "readdir"

// linuxInterest retains a bounded failed frontier for one target.
type linuxInterest struct {
	// path is the desired physical target.
	path string
	// mode describes the expected extent.
	mode liveworkspace.WatchMode
	// generation identifies the exclusion and registration policy.
	generation uint64
	// failures stores sparse unresolved subtrees and original causes.
	failures map[string]error
}

// newLinuxInterest constructs coverage state for a fresh request.
func newLinuxInterest(target liveworkspace.WatchTarget) *linuxInterest {
	return &linuxInterest{
		path:       target.Path,
		mode:       target.Mode,
		generation: target.Generation,
		failures:   make(map[string]error),
	}
}

// fail stores unresolved coverage, collapsing an oversized frontier to its target.
func (i *linuxInterest) fail(path string, err error) {
	if len(i.failures) >= pathLimit {
		clear(i.failures)
		path = i.path
	}
	i.failures[path] = err
}

// clear discards prior failures covered by a branch reconciliation.
func (i *linuxInterest) clear(root string) {
	for path := range i.failures {
		if under(root, path) {
			delete(i.failures, path)
		}
	}
}

// checkFile rejects unsupported entries while allowing a parent watch to detect a future regular file.
func (i *linuxInterest) checkFile(path string) bool {
	_, failed := i.failures[path]
	_, err := entry(path, false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		i.fail(path, err)
		return true
	}
	delete(i.failures, path)
	return failed
}

// unavailable returns one unresolved portion, prioritizing the root guard if present.
func (i *linuxInterest) unavailable() (string, error) {
	if err := i.failures[i.path]; err != nil {
		return i.path, err
	}
	for path, err := range i.failures {
		return path, err
	}
	return "", nil
}

// walk installs each directory before scanning its immediate children.
func (p *platform) walk(s *Service, target liveworkspace.WatchTarget, interest *linuxInterest, path string) {
	select {
	case <-s.stop:
		return
	default:
	}
	if skipTree(target, path, true) {
		return
	}
	if err := p.addDir(target.ID, path); err != nil {
		interest.fail(path, err)
		return
	}
	q := []string{path}
	for len(q) != 0 && p.uncertain == nil {
		select {
		case <-s.stop:
			return
		default:
		}
		var dir string
		dir, q = q[0], q[1:]
		if err := p.walkChildren(target, dir, interest, &q); err != nil {
			interest.fail(dir, err)
		}
	}
}

// walkChildren enumerates a validated directory without following a swapped final symlink.
func (p *platform) walkChildren(target liveworkspace.WatchTarget, path string,
	interest *linuxInterest, q *[]string,
) (result error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return &fs.PathError{
			Op:   readDirOp,
			Path: path,
			Err:  err,
		}
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { result = errors.Join(result, file.Close()) }()
	var stat unix.Stat_t
	if statErr := unix.Fstat(fd, &stat); statErr != nil {
		return &fs.PathError{
			Op:   readDirOp,
			Path: path,
			Err:  statErr,
		}
	}
	if statIdentity(stat) != p.dirs[path].identity {
		p.uncertain = errBinding
		return errBinding
	}
	for {
		entries, readErr := file.ReadDir(dirPage)
		for _, child := range entries {
			if !child.IsDir() {
				continue
			}
			name := filepath.Join(path, child.Name())
			if skipTree(target, name, true) {
				continue
			}
			if err = p.addDir(target.ID, name); err != nil {
				interest.fail(name, err)
				continue
			}
			*q = append(*q, name)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// directoryRoot is the directory requiring ancestor guards.
func directoryRoot(target liveworkspace.WatchTarget) string {
	if target.Mode == liveworkspace.WatchModeNarrowFile {
		return filepath.Dir(target.Path)
	}
	return target.Path
}

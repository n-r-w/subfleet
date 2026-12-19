package projectdir

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

const (
	listFiles       = "ls-files"
	zeroTerminated  = "-z"
	cached          = "--cached"
	others          = "--others"
	excludeStandard = "--exclude-standard"
	ignoreFile      = ".gitignore"
	gitDir          = ".git"
	hgDir           = ".hg"
	svnDir          = ".svn"
)

var errTruncated = errors.New("more file suggestions available")

type search struct {
	adapter *Review
	root    *os.Root
	query   string
	limit   int
	paths   []string
	seen    map[string]bool
}

// Search stops at the first additional match rather than retaining a file index.
func (s *Review) Search(ctx context.Context, cwd, query string, limit int) (_ []string, _ bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if dirErr := s.directory(cwd); dirErr != nil {
		return nil, false, dirErr
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	m := search{
		adapter: s,
		root:    root,
		query:   strings.ToLower(query),
		limit:   limit,
		paths:   nil,
		seen:    make(map[string]bool),
	}
	err = readGit(ctx, cwd, nil, m.scan, listFiles, zeroTerminated, cached, others, excludeStandard)
	if errors.Is(err, review.ErrGitUnavailable) || errors.Is(err, review.ErrNotRepository) {
		err = m.walk(ctx, ".", nil)
	}
	if errors.Is(err, errTruncated) {
		return m.paths, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return m.paths, false, nil
}

func (m *search) scan(r io.Reader) error {
	return scanPaths(r, func(path string) error {
		if !m.matches(path) || m.adapter.blocked(m.root.Name(), path) {
			return nil
		}
		// Cached entries may survive replacement of a tracked parent by a symlink.
		for i := range path {
			if path[i] != '/' {
				continue
			}
			info, err := m.root.Lstat(path[:i])
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return nil
			}
		}
		return m.add(path)
	})
}

func scanPaths(r io.Reader, visit func(string) error) error {
	const maxList = 64 << 20
	in := &io.LimitedReader{
		R: r,
		N: maxList,
	}
	reader := bufio.NewReader(in)
	for {
		name, err := reader.ReadString(0)
		if in.N == 0 {
			return errOutputLimit
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		path := strings.TrimSuffix(name, "\x00")
		if visitErr := visit(path); visitErr != nil {
			return visitErr
		}
	}
}

func (m *search) matches(path string) bool {
	return !m.seen[path] && strings.Contains(strings.ToLower(path), m.query)
}

func (m *search) add(path string) error {
	info, err := m.root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	if len(m.paths) >= m.limit {
		return errTruncated
	}
	m.paths = append(m.paths, path)
	m.seen[path] = true
	return nil
}

func (m *search) walk(ctx context.Context, dir string, patterns []gitignore.Pattern) (err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	patterns, err = m.patterns(dir, patterns)
	if err != nil {
		return err
	}
	matcher := gitignore.NewMatcher(patterns)
	d, err := m.root.Open(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	const batch = 128
	for {
		entries, readErr := d.ReadDir(batch)
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		for _, entry := range entries {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			path := filepath.Join(dir, entry.Name())
			if m.skip(path, entry, matcher) {
				continue
			}
			if entry.IsDir() {
				err = m.walk(ctx, path, patterns)
			} else if m.matches(path) {
				err = m.add(path)
			}
			if err != nil {
				return err
			}
		}
	}
}

func (m *search) skip(path string, entry fs.DirEntry, matcher gitignore.Matcher) bool {
	name := entry.Name()
	return name == gitDir || name == hgDir || name == svnDir || entry.Type()&os.ModeSymlink != 0 ||
		m.adapter.blocked(m.root.Name(), path) || matcher.Match(strings.Split(path, "/"), entry.IsDir())
}

func (m *search) patterns(dir string, patterns []gitignore.Pattern) ([]gitignore.Pattern, error) {
	path := filepath.Join(dir, ignoreFile)
	if m.adapter.blocked(m.root.Name(), path) {
		return patterns, nil
	}
	info, err := m.root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return patterns, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return patterns, nil
	}
	data, err := regularBytes(m.root, path)
	if err != nil {
		return nil, err
	}
	var domain []string
	if dir != "." {
		domain = strings.Split(dir, "/")
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" && !strings.HasPrefix(line, "#") {
			patterns = append(patterns, gitignore.ParsePattern(line, domain))
		}
	}
	return patterns, nil
}

// The root prevents escapes through replaced parent directories. Never open a
// symlink target or block on a FIFO substituted for a file after enumeration.
func regularBytes(root *os.Root, path string) (_ []byte, err error) {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	var data bytes.Buffer
	_, err = io.Copy(&data, io.LimitReader(f, maxContent+1))
	if data.Len() > maxContent {
		return nil, errOutputLimit
	}
	return data.Bytes(), err
}

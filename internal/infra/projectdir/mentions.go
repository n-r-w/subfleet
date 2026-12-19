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
	"slices"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

const (
	listFiles         = "ls-files"
	zeroTerminated    = "-z"
	cached            = "--cached"
	others            = "--others"
	excludeStandard   = "--exclude-standard"
	ignoreFile        = ".gitignore"
	gitDir            = ".git"
	hgDir             = ".hg"
	svnDir            = ".svn"
	maxScanCandidates = 50_000
)

var errTruncated = errors.New("more file suggestions available")

type search struct {
	adapter      *Review
	root         *os.Root
	query        string
	limit        int
	matched      []mentionScore
	seen         map[string]bool
	verifiedDirs map[string]bool
	seenDirs     map[string]bool
	capped       bool
}

// Search scores matching files and parent directories before truncating to limit.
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
		adapter:      s,
		root:         root,
		query:        query,
		limit:        limit,
		matched:      nil,
		seen:         make(map[string]bool),
		verifiedDirs: make(map[string]bool),
		seenDirs:     make(map[string]bool),
		capped:       false,
	}
	err = readGit(ctx, cwd, nil, m.scan, listFiles, zeroTerminated, cached, others, excludeStandard)
	if errors.Is(err, review.ErrGitUnavailable) || errors.Is(err, review.ErrNotRepository) {
		err = m.walk(ctx, ".", nil)
	}
	if errors.Is(err, errTruncated) {
		m.capped = true
		err = nil
	}
	if err != nil {
		return nil, false, err
	}
	slices.SortFunc(m.matched, compareMention)
	truncated := m.capped || len(m.matched) > m.limit
	n := min(len(m.matched), m.limit)
	paths := make([]string, n)
	for i := range n {
		paths[i] = m.matched[i].path
	}
	return paths, truncated, nil
}

func (m *search) scan(r io.Reader) error {
	return scanPaths(r, func(path string) error {
		if m.seen[path] || m.adapter.blocked(m.root.Name(), path) {
			return nil
		}
		// Cached entries may survive replacement of a tracked parent by a symlink.
		if !m.verifyParents(path) {
			return nil
		}
		return m.add(path)
	})
}

func (m *search) verifyParents(path string) bool {
	for i := range path {
		if path[i] != '/' {
			continue
		}
		dir := path[:i]
		if ok, known := m.verifiedDirs[dir]; known {
			if !ok {
				return false
			}
			continue
		}
		info, err := m.root.Lstat(dir)
		valid := err == nil && info.IsDir()
		m.verifiedDirs[dir] = valid
		if !valid {
			return false
		}
	}
	return true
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

func (m *search) recordCandidate(path string) {
	if score, ok := scoreMention(path, m.query); ok {
		m.matched = append(m.matched, score)
	}
}

func (m *search) recordParents(path string) {
	for i := range path {
		if path[i] != '/' {
			continue
		}
		dir := path[:i]
		if m.seenDirs[dir] {
			continue
		}
		m.seenDirs[dir] = true
		if m.adapter.blocked(m.root.Name(), dir) {
			continue
		}
		m.recordCandidate(dir + "/")
	}
}

func (m *search) add(path string) error {
	if m.seen[path] {
		return nil
	}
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
	if len(m.seen) >= maxScanCandidates {
		return errTruncated
	}
	m.seen[path] = true
	m.recordParents(path)
	m.recordCandidate(path)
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
			} else {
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

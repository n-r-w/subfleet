package projectdir

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
)

// Git ls-files flags, VCS metadata directory names, and mention candidate cap.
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

// errTruncated signals that candidate enumeration stopped at maxScanCandidates.
var errTruncated = errors.New("more file suggestions available")

// search holds per-query state for enumerating and scoring mention candidates within root.
type search struct {
	projectRoot                    // Root and policy shared with tree listing and file admission.
	includeIgnored bool            // Whether enumeration includes Git-ignored entries.
	membershipOnly bool            // Whether to omit ignore classification of the selected matches.
	scanned        int             // Number of candidates examined before early truncation.
	query          string          // query is the user-supplied mention filter.
	limit          int             // limit caps the number of returned suggestions.
	matched        []mentionScore  // matched accumulates scored files and parent directories.
	seen           map[string]bool // seen deduplicates files and queued checkouts across Git records and walk visits.
	verifiedDirs   map[string]bool // verifiedDirs caches Lstat directory checks for tracked parent paths.
	seenDirs       map[string]bool // seenDirs deduplicates emitted parent directory suggestions.
	capped         bool            // capped records whether enumeration hit maxScanCandidates.
}

// newSearch prepares a bounded scan under the project's admission policy.
func newSearch(root projectRoot, query string, includeIgnored, membershipOnly bool, limit int) *search {
	return &search{
		projectRoot:    root,
		includeIgnored: includeIgnored,
		membershipOnly: membershipOnly,
		scanned:        0,
		query:          query,
		limit:          max(0, min(limit, filebrowser.SearchLimit)),
		matched:        nil,
		seen:           make(map[string]bool),
		verifiedDirs:   make(map[string]bool),
		seenDirs:       make(map[string]bool),
		capped:         false,
	}
}

// NavigationPaths walks admitted files with local ignore rules without invoking Git or ranking suggestions.
func (s *Browser) NavigationPaths(ctx context.Context, root string) (_ []string, truncated bool, err error) {
	dir, err := s.openProject(root)
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, dir.root.Close()) }()
	scan := newSearch(dir, "", false, true, 0)
	var paths []string
	err = scan.walk(ctx, ".", nil, func(path string) { paths = append(paths, filepath.Join(root, path)) })
	if errors.Is(err, errTruncated) {
		truncated, err = true, nil
	}
	slices.Sort(paths)
	return paths, truncated, err
}

// SearchProjectFiles ranks files and directories within the verified project root.
func (s *Browser) SearchProjectFiles(
	ctx context.Context,
	cwd, query string,
	includeIgnored, membershipOnly bool,
	limit int,
) (_ filebrowser.SearchListing, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	root, err := s.openProject(cwd)
	if err != nil {
		return filebrowser.SearchListing{}, err
	}
	defer func() { err = errors.Join(err, root.root.Close()) }()
	m := newSearch(root, query, includeIgnored, membershipOnly, limit)
	if includeIgnored {
		err = m.walk(ctx, ".", nil, m.recordFile)
	} else {
		err = m.discoverGit(ctx)
	}
	if errors.Is(err, errTruncated) {
		m.capped, err = true, nil
	}
	if err != nil {
		return filebrowser.SearchListing{}, err
	}
	return m.results(ctx)
}

// results materializes only the top ranked candidates and classifies their ignore status when requested.
func (m *search) results(ctx context.Context) (filebrowser.SearchListing, error) {
	slices.SortFunc(m.matched, compareMention)
	count := min(len(m.matched), m.limit)
	entries := make([]filebrowser.Entry, 0, count)
	for _, match := range m.matched[:count] {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return filebrowser.SearchListing{}, ctxErr
		}
		rel := strings.TrimSuffix(match.path, "/")
		info, err := m.stat(rel)
		if unavailableEntry(err) {
			continue
		}
		if err != nil {
			return filebrowser.SearchListing{}, err
		}
		if info.IsDir() || info.Mode().IsRegular() {
			entries = append(entries, browserEntry(filepath.Base(rel), rel, filepath.Join(m.root.Name(), rel), info))
		}
	}
	if m.includeIgnored && !m.membershipOnly {
		if err := m.markIgnored(ctx, entries); err != nil {
			return filebrowser.SearchListing{}, err
		}
	}
	return filebrowser.SearchListing{
		RootPath:  m.root.Name(),
		Entries:   entries,
		Truncated: m.capped || len(m.matched) > m.limit,
	}, nil
}

// scanCandidate bounds all examined entries, not only matches or admitted regular files.
func (m *search) scanCandidate() error {
	if m.scanned >= maxScanCandidates {
		return errTruncated
	}
	m.scanned++
	return nil
}

// discoverGit enumerates nested checkouts only after the parent command has finished.
func (m *search) discoverGit(ctx context.Context) error {
	pending, err := m.scanGit(ctx, ".")
	if errors.Is(err, review.ErrGitUnavailable) || errors.Is(err, review.ErrNotRepository) {
		return m.walk(ctx, ".", nil, m.recordFile)
	}
	if err != nil {
		return err
	}
	for len(pending) > 0 {
		nested, scanErr := m.scanGit(ctx, pending[0])
		if scanErr != nil {
			return scanErr
		}
		pending = append(pending[1:], nested...)
	}
	return nil
}

// scanGit records admissible files and discovers nested checkouts relative to the project root.
func (m *search) scanGit(ctx context.Context, dir string) ([]string, error) {
	prefix := ""
	if dir != "." {
		prefix = dir + "/"
	}
	var nested []string
	err := readGit(ctx, filepath.Join(m.root.Name(), dir), nil, func(r io.Reader) error {
		return scanPaths(r, func(path string) error {
			// Git emits gitlinks as paths and untracked repositories with a trailing slash.
			path = prefix + strings.TrimSuffix(path, "/")
			checkout, err := m.recordGitPath(path)
			if checkout {
				nested = append(nested, path)
			}
			return err
		})
	}, listFiles, zeroTerminated, cached, others, excludeStandard)
	return nested, err
}

// verifyParents checks that every parent segment of path is a real directory under root.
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
		info, err := m.lstat(dir)
		valid := err == nil && info.IsDir()
		m.verifiedDirs[dir] = valid
		if !valid {
			return false
		}
	}
	return true
}

// scanPaths streams NUL-terminated paths from r up to maxList bytes.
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

// recordCandidate appends path to matched when it matches query.
func (m *search) recordCandidate(path string) {
	if score, ok := scoreMention(path, m.query); ok {
		m.matched = append(m.matched, score)
	}
}

// recordParents emits each unblocked ancestor directory of path once.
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
		if m.denied(dir) {
			continue
		}
		m.recordCandidate(dir + "/")
	}
}

// recordGitPath records a regular file or reports a real nested checkout to enumerate.
func (m *search) recordGitPath(path string) (bool, error) {
	if err := m.scanCandidate(); err != nil {
		return false, err
	}
	if m.seen[path] || !validProjectPath(path) || m.denied(path) {
		return false, nil
	}
	// Cached entries may survive replacement of a tracked parent by a symlink.
	if !m.verifyParents(path) {
		return false, nil
	}
	info, err := m.lstat(path)
	if unavailableEntry(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode().IsRegular() {
		m.recordFile(path)
		return false, nil
	}
	if !info.IsDir() {
		return false, nil
	}
	marker, err := m.lstat(filepath.Join(path, gitDir))
	if unavailableEntry(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !marker.IsDir() && !marker.Mode().IsRegular() {
		return false, nil
	}
	m.seen[path] = true
	return true, nil
}

// recordFile includes the verified file and its deduplicated parent directories in ranking.
func (m *search) recordFile(path string) {
	m.seen[path] = true
	m.recordParents(path)
	m.recordCandidate(path)
}

// walk recursively enumerates candidates when Git cannot enumerate them or ignored entries are requested.
func (m *search) walk(ctx context.Context, dir string, patterns []gitignore.Pattern, visit func(string)) (err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var matcher gitignore.Matcher
	if !m.includeIgnored {
		patterns, err = m.patterns(dir, patterns)
		if err != nil {
			return err
		}
		matcher = gitignore.NewMatcher(patterns)
	}
	d, err := m.root.Open(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	const batch = 128
	for {
		names, readErr := d.Readdirnames(batch)
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		for _, name := range names {
			if entryErr := m.walkEntry(ctx, dir, name, patterns, matcher, visit); entryErr != nil {
				return entryErr
			}
		}
	}
}

// walkEntry checks policy before accessing a child and descends only into admitted real directories.
func (m *search) walkEntry(
	ctx context.Context,
	dir, name string,
	patterns []gitignore.Pattern,
	matcher gitignore.Matcher,
	visit func(string),
) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err := m.scanCandidate(); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if !validProjectPath(path) || name == hgDir || name == svnDir {
		return nil
	}
	info, err := m.lstat(path)
	if unavailableEntry(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if matcher != nil && matcher.Match(strings.Split(path, "/"), info.IsDir()) {
		return nil
	}
	if info.IsDir() {
		if m.includeIgnored && !m.seenDirs[path] {
			m.seenDirs[path] = true
			m.recordCandidate(path + "/")
		}
		return m.walk(ctx, path, patterns, visit)
	}
	if info.Mode().IsRegular() {
		visit(path)
	}
	return nil
}

// patterns loads and appends gitignore rules from dir/.gitignore when present and allowed.
func (p projectRoot) patterns(dir string, patterns []gitignore.Pattern) ([]gitignore.Pattern, error) {
	path := filepath.Join(dir, ignoreFile)
	if p.denied(path) {
		return patterns, nil
	}
	info, err := p.root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return patterns, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return patterns, nil
	}
	data, err := regularBytes(p.root, path)
	if err != nil {
		return nil, err
	}
	// Keep each ancestor's cached rules immutable when appending nested rules.
	patterns = slices.Clip(patterns)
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

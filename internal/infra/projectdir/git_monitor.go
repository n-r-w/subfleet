package projectdir

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

var _ liveworkspace.GitMetadataResolver = (*Review)(nil)

// Git metadata flags and limits for an immutable watcher pruning snapshot.
const (
	gitPathFormat       = "--path-format=absolute"
	gitRefsPath         = "refs"
	gitPathFlag         = "--git-path"
	gitConfigCommand    = "config"
	gitExcludesVariable = "core.excludesFile"
	maxTrackedPrefixes  = 50_000
	maxIgnoreBytes      = 256 << 10
)

// Narrow Git metadata names resolved relative to the selected working directory.
const (
	inventoryName = "worktrees"
	identityName  = "HEAD"
)

// watchPath asks Git to distinguish shared repository paths from private controls.
func (s *Review) watchPath(ctx context.Context, dir, name string) (string, error) {
	out, err := gitOutput(ctx, dir, nil, maxIgnoreBytes, revParseCommand, gitPathFormat, gitPathFlag, name)
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(string(out), "\n")
	if !filepath.IsAbs(path) || s.browser.files.IsDenied(path) {
		return "", review.ErrProtected
	}
	return path, nil
}

// ResolveWorktreeInventoryWatch observes membership without walking the working tree.
func (s *Review) ResolveWorktreeInventoryWatch(ctx context.Context, root string) (liveworkspace.WatchBinding, error) {
	actual, err := s.Worktree(ctx, root)
	if err != nil {
		return liveworkspace.WatchBinding{}, err
	}
	if actual != root {
		return liveworkspace.WatchBinding{}, review.ErrStale
	}
	path, err := s.watchPath(ctx, root, inventoryName)
	if err != nil {
		return liveworkspace.WatchBinding{}, err
	}
	common := filepath.Dir(path)
	if !filepath.IsAbs(common) || s.browser.files.IsDenied(common) {
		return liveworkspace.WatchBinding{}, review.ErrProtected
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if dirErr := s.directory(common); dirErr != nil {
			return liveworkspace.WatchBinding{}, dirErr
		}
		binding := gitWatchBinding(common, liveworkspace.WatchModeNarrowDir, nil, absentWorktreesHint(common, path))
		binding.InventoryRole = liveworkspace.WatchInventoryAbsentParent
		return binding, nil
	case err != nil:
		return liveworkspace.WatchBinding{}, err
	case !info.IsDir():
		return liveworkspace.WatchBinding{}, review.ErrStale
	default:
		binding := gitWatchBinding(path, liveworkspace.WatchModeNarrowDir, nil, gitControlHint)
		binding.InventoryRole = liveworkspace.WatchInventoryOptionalChild
		return binding, nil
	}
}

// absentWorktreesHint accepts Linux child paths and Darwin parent-only vnode notifications.
func absentWorktreesHint(common, child string) func(string) liveworkspace.BindingHint {
	return func(path string) liveworkspace.BindingHint {
		if path == common || path == child {
			return liveworkspace.RecheckHint
		}
		return liveworkspace.IgnoreHint
	}
}

// ignoreChildWritesHint leaves directory identity changes to native loss detection.
func ignoreChildWritesHint(string) liveworkspace.BindingHint { return liveworkspace.IgnoreHint }

// ResolveCheckoutIdentityWatch observes the directory and its private HEAD when available.
func (s *Review) ResolveCheckoutIdentityWatch(ctx context.Context, dir string) ([]liveworkspace.WatchBinding, error) {
	binding := gitWatchBinding(dir, liveworkspace.WatchModeNarrowDir, nil, ignoreChildWritesHint)
	binding.InventoryRole = liveworkspace.WatchInventoryCheckoutDir
	path, err := s.watchPath(ctx, dir, identityName)
	if errors.Is(err, review.ErrNotRepository) || errors.Is(err, review.ErrProtected) {
		return []liveworkspace.WatchBinding{binding}, nil
	}
	if err != nil {
		return nil, err
	}
	return []liveworkspace.WatchBinding{
		binding,
		gitWatchBinding(path, liveworkspace.WatchModeNarrowFile, nil, gitRefHint),
	}, nil
}

// ResolveGitWatch guards the actual worktree root and discovers the private and common controls through Git.
func (s *Review) ResolveGitWatch(ctx context.Context, root string) ([]liveworkspace.WatchBinding, error) {
	actual, err := s.Worktree(ctx, root)
	if err != nil {
		return nil, err
	}
	if actual != root {
		return nil, review.ErrStale
	}
	controls, err := s.gitControlPaths(ctx, root)
	if err != nil {
		return nil, err
	}
	skip, worktreeHint := s.gitWatchPolicy(ctx, root, controls[gitExcludesVariable], controls["info/exclude"])
	bindings := []liveworkspace.WatchBinding{
		gitWatchBinding(root, liveworkspace.WatchModeRecursive, skip, worktreeHint),
	}
	for name, path := range controls {
		mode := liveworkspace.WatchModeNarrowFile
		if name == gitRefsPath {
			mode = liveworkspace.WatchModeRecursive
		}
		hint := gitControlHint
		if name == gitRefsPath {
			hint = gitRefHint
		}
		bindings = append(bindings, gitWatchBinding(path, mode, nil, hint))
	}
	// The checkout's .git entry is the binding, not authority to derive private or common paths.
	marker := filepath.Join(root, gitDir)
	if stat, statErr := os.Lstat(marker); statErr == nil && stat.Mode().IsRegular() {
		bindings = append(bindings, gitWatchBinding(marker, liveworkspace.WatchModeNarrowFile, nil, gitControlHint))
	}
	return bindings, nil
}

// gitWatchBinding creates a non-expiring control or recursive data watch.
func gitWatchBinding(path string, mode liveworkspace.WatchMode, skip func(string) bool,
	hint func(string) liveworkspace.BindingHint,
) liveworkspace.WatchBinding {
	return liveworkspace.WatchBinding{
		InventoryRole: liveworkspace.WatchInventoryNone,
		Path:          path,
		Mode:          mode,
		SkipDir:       skip,
		Hint:          hint,
		Expires:       mo.None[time.Time](),
		GrantOwner:    mo.None[liveworkspace.GrantOwner](),
	}
}

// gitControlHint re-resolves metadata and tracked prefixes after a control file changes.
func gitControlHint(string) liveworkspace.BindingHint { return liveworkspace.RecheckHint }

// gitRefHint ignores transient lock files without losing ref updates.
func gitRefHint(path string) liveworkspace.BindingHint {
	if strings.HasSuffix(path, ".lock") {
		return liveworkspace.IgnoreHint
	}
	return liveworkspace.DirtyHint
}

// gitControlPaths asks Git to resolve paths independently for a main or linked worktree.
func (s *Review) gitControlPaths(ctx context.Context, root string) (map[string]string, error) {
	names := []string{"index", "HEAD", "config.worktree", "config", "packed-refs", gitRefsPath, "info/exclude"}
	const argsPerPath = 2
	base := [...]string{revParseCommand, gitPathFormat}
	args := append(make([]string, 0, len(base)+argsPerPath*len(names)), base[:]...)
	for _, name := range names {
		args = append(args, gitPathFlag, name)
	}
	out, err := gitOutput(ctx, root, nil, maxIgnoreBytes, args...)
	if err != nil {
		return nil, err
	}
	paths := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(paths) != len(names) {
		return nil, errors.New("could not identify Git control paths")
	}
	controls := make(map[string]string, len(paths)+1)
	for i, path := range paths {
		if filepath.IsAbs(path) && !s.browser.files.IsDenied(path) {
			controls[names[i]] = path
		}
	}
	global, err := gitOutput(
		ctx,
		root,
		nil,
		maxIgnoreBytes,
		gitConfigCommand,
		"--null",
		"--path",
		"--get",
		gitExcludesVariable,
	)
	if err != nil {
		if path := s.defaultGitExcludes(); path != "" {
			controls[gitExcludesVariable] = path
		}
	} else {
		path := strings.TrimSuffix(string(global), "\x00")
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if !s.browser.files.IsDenied(path) {
			controls[gitExcludesVariable] = path
		}
	}
	return controls, nil
}

// defaultGitExcludes identifies Git's XDG default when present and permitted.
func (s *Review) defaultGitExcludes() string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" && s.browser.homePath != "" {
		config = filepath.Join(s.browser.homePath, ".config")
	}
	if !filepath.IsAbs(config) {
		return ""
	}
	physical, info, err := s.browser.files.ResolvePath(filepath.Join(config, "git", "ignore"))
	if err == nil && info.Mode().IsRegular() {
		return physical
	}
	return ""
}

// gitWatchPolicy snapshots root rules and tracked exceptions for directory pruning and path hints.
func (s *Review) gitWatchPolicy(ctx context.Context, root, globalExcludes, infoExcludes string) (
	skipDir func(string) bool, classify func(string) liveworkspace.BindingHint,
) {
	prefixes, matcher := s.gitWatchSnapshot(ctx, root, globalExcludes, infoExcludes)
	ignoredAtRoot := func(rel string, directory bool) bool {
		_, tracked := prefixes[rel]
		// Below the root a nearer ignore file may override the snapshot.
		return matcher != nil && !tracked && rel != "." && rel != ignoreFile && filepath.Dir(rel) == "." &&
			matcher.Match([]string{rel}, directory)
	}
	skip := func(rel string) bool {
		return s.browser.files.IsDenied(filepath.Join(root, rel)) || ignoredAtRoot(rel, true)
	}
	hint := func(path string) liveworkspace.BindingHint {
		if filepath.Base(path) == ignoreFile {
			return liveworkspace.RecheckHint
		}
		if matcher != nil {
			if rel, err := filepath.Rel(root, path); err == nil && ignoredAtRoot(rel, false) {
				return liveworkspace.IgnoreHint
			}
		}
		return liveworkspace.DirtyHint
	}
	return skip, hint
}

// gitWatchSnapshot returns a complete root ignore policy or leaves Git filtering disabled.
func (s *Review) gitWatchSnapshot(ctx context.Context, root, globalExcludes, infoExcludes string) (
	map[string]struct{}, gitignore.Matcher,
) {
	prefixes := make(map[string]struct{})
	err := readGit(ctx, root, nil, func(r io.Reader) error {
		return scanPaths(r, func(path string) error {
			first, _, _ := strings.Cut(path, "/")
			prefixes[first] = struct{}{}
			if len(prefixes) > maxTrackedPrefixes {
				return errOutputLimit
			}
			return nil
		})
	}, listFiles, zeroTerminated, cached)
	if err != nil {
		return nil, nil
	}
	var patterns []gitignore.Pattern
	for _, file := range []string{globalExcludes, infoExcludes, filepath.Join(root, ignoreFile)} {
		if file == "" {
			continue
		}
		patterns, err = s.readWatchPatterns(ctx, file, patterns)
		if err != nil {
			return nil, nil
		}
	}
	return prefixes, gitignore.NewMatcher(patterns)
}

// readWatchPatterns appends a permitted ignore file in increasing precedence order.
func (s *Review) readWatchPatterns(
	ctx context.Context,
	path string,
	patterns []gitignore.Pattern,
) (_ []gitignore.Pattern, err error) {
	file, err := s.browser.files.Open(ctx, path)
	if errors.Is(err, os.ErrNotExist) {
		return patterns, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Content.Close()) }()
	if file.Size > maxIgnoreBytes {
		return nil, errOutputLimit
	}
	scan := bufio.NewScanner(io.LimitReader(file.Content, maxIgnoreBytes+1))
	for scan.Scan() {
		line := scan.Text()
		if line != "" && !strings.HasPrefix(line, "#") {
			patterns = append(patterns, gitignore.ParsePattern(line, nil))
		}
	}
	return patterns, scan.Err()
}

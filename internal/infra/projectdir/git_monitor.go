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
	skip := s.gitPruning(ctx, root, controls["info/exclude"], controls[gitExcludesVariable])
	bindings := []liveworkspace.WatchBinding{
		gitWatchBinding(root, liveworkspace.WatchModeRecursive, skip, gitWorktreeHint),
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
		Path:       path,
		Mode:       mode,
		SkipDir:    skip,
		Hint:       hint,
		Expires:    time.Time{},
		GrantOwner: mo.None[liveworkspace.GrantOwner](),
	}
}

// gitWorktreeHint refreshes the ignore snapshot after a changed rule.
func gitWorktreeHint(path string) liveworkspace.BindingHint {
	if filepath.Base(path) == ignoreFile {
		return liveworkspace.RecheckHint
	}
	return liveworkspace.DirtyHint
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

// gitPruning snapshots root rules and tracked paths (including ancestor directories) before native callbacks run.
func (s *Review) gitPruning(ctx context.Context, root, infoExcludes, globalExcludes string) func(string) bool {
	prefixes := make(map[string]struct{})
	err := readGit(ctx, root, nil, func(r io.Reader) error {
		return scanPaths(r, func(path string) error {
			for dir := filepath.FromSlash(path); dir != "."; dir = filepath.Dir(dir) {
				prefixes[dir] = struct{}{}
				if len(prefixes) > maxTrackedPrefixes {
					return errOutputLimit
				}
			}
			return nil
		})
	}, listFiles, zeroTerminated, cached)
	var matcher gitignore.Matcher
	if err == nil {
		var patterns []gitignore.Pattern
		for _, file := range []string{globalExcludes, infoExcludes, filepath.Join(root, ignoreFile)} {
			if file == "" {
				continue
			}
			patterns, err = s.readWatchPatterns(ctx, file, patterns)
			if err != nil {
				break
			}
		}
		if err == nil {
			matcher = gitignore.NewMatcher(patterns)
		}
	}
	if matcher == nil {
		prefixes = nil
	}
	return func(rel string) bool {
		if s.browser.files.IsDenied(filepath.Join(root, rel)) {
			return true
		}
		_, tracked := prefixes[rel]
		// The watcher supplies directory components only. Below the root a nearer ignore file may override the snapshot.
		return matcher != nil && !tracked && rel != ignoreFile && filepath.Dir(rel) == "." &&
			matcher.Match([]string{rel}, true)
	}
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

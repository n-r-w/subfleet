package projectdir

import (
	"context"
	"errors"
	"io"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
)

// ListProjectTree lists immediate children within the verified project root.
func (s *Browser) ListProjectTree(
	ctx context.Context,
	root, relPath string,
	includeIgnored, membershipOnly bool,
) (filebrowser.TreeListing, error) {
	return s.projectTree(ctx, root, relPath, includeIgnored, membershipOnly, "", folderLimit)
}

// projectTree applies an optional name fragment before truncating a directory listing.
func (s *Browser) projectTree(
	ctx context.Context,
	root, relPath string,
	includeIgnored, membershipOnly bool,
	filter string,
	limit int,
) (_ filebrowser.TreeListing, err error) {
	if relPath != "" && !validProjectPath(relPath) {
		return filebrowser.TreeListing{}, filebrowser.ErrInvalidPath
	}
	dir, err := s.openProject(root)
	if err != nil {
		return filebrowser.TreeListing{}, err
	}
	defer func() { err = errors.Join(err, dir.root.Close()) }()
	entries, err := dir.children(ctx, relPath, strings.ToLower(filter))
	if err != nil {
		return filebrowser.TreeListing{}, err
	}
	// Filtering still needs classification even when the caller does not display ignore state.
	if !includeIgnored || !membershipOnly {
		if ignoreErr := dir.markIgnored(ctx, entries); ignoreErr != nil {
			return filebrowser.TreeListing{}, ignoreErr
		}
	}
	if !includeIgnored {
		visible := entries[:0]
		for _, entry := range entries {
			if !entry.Ignored {
				visible = append(visible, entry)
			}
		}
		entries = visible
	}
	sortEntries(entries, strings.ToLower(filter))
	return filebrowser.TreeListing{
		RootPath:  root,
		Path:      relPath,
		Entries:   entries[:min(len(entries), limit)],
		Truncated: len(entries) > limit,
	}, nil
}

// children reads immediate regular files and real directories without following links.
func (p projectRoot) children(ctx context.Context, relPath, filter string) ([]filebrowser.Entry, error) {
	if relPath != "" {
		info, err := p.stat(relPath)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, filebrowser.ErrNotDirectory
		}
	} else {
		relPath = "."
	}
	children, err := p.entryNames(relPath)
	if err != nil {
		return nil, err
	}
	entries := make([]filebrowser.Entry, 0)
	for _, name := range children {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if !utf8.ValidString(name) || name == gitDir || !strings.Contains(strings.ToLower(name), filter) {
			continue
		}
		childPath := path.Join(relPath, name)
		info, childErr := p.lstat(childPath)
		if unavailableEntry(childErr) {
			continue
		}
		if childErr != nil {
			return nil, childErr
		}
		if info.IsDir() || info.Mode().IsRegular() {
			entries = append(
				entries,
				browserEntry(name, childPath, filepath.Join(p.root.Name(), filepath.FromSlash(childPath)), info),
			)
		}
	}
	return entries, nil
}

// entryNames lists names without implicit child stat calls before policy checks.
func (p projectRoot) entryNames(relPath string) (_ []string, err error) {
	dir, err := p.root.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	return dir.Readdirnames(-1)
}

// markIgnored batches paths by enclosing checkout; Git rejects submodule descendants in a parent batch.
func (p projectRoot) markIgnored(ctx context.Context, entries []filebrowser.Entry) error {
	groups := make(map[string][]int)
	checkouts := make(map[string]string)
	for i := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		checkout, err := p.ignoreCheckout(path.Dir(entries[i].Path), checkouts)
		if err != nil {
			return err
		}
		groups[checkout] = append(groups[checkout], i)
	}
	for dir, indexes := range groups {
		if err := p.markCheckoutIgnored(ctx, entries, dir, indexes); err != nil {
			return err
		}
	}
	return nil
}

// ignoreCheckout discovers direct Git markers only along already verified ancestor directories.
func (p projectRoot) ignoreCheckout(dir string, cache map[string]string) (string, error) {
	if dir == "." {
		return dir, nil
	}
	if found, ok := cache[dir]; ok {
		return found, nil
	}
	info, err := p.lstat(path.Join(dir, gitDir))
	switch {
	case err == nil && (info.IsDir() || info.Mode().IsRegular()):
		cache[dir] = dir
		return dir, nil
	case err != nil && !unavailableEntry(err):
		return "", err
	}
	found, err := p.ignoreCheckout(path.Dir(dir), cache)
	if err == nil {
		cache[dir] = found
	}
	return found, err
}

// markCheckoutIgnored checks a single enclosing checkout, preserving actual Git failures.
func (p projectRoot) markCheckoutIgnored(
	ctx context.Context,
	entries []filebrowser.Entry,
	dir string,
	indexes []int,
) error {
	if p.denied(dir) {
		return filebrowser.ErrProtected
	}
	prefix := ""
	if dir != "." {
		prefix = dir + "/"
	}
	var input strings.Builder
	lookup := make(map[string]int, len(indexes))
	for _, i := range indexes {
		// The explicit ./ also protects filenames beginning with pathspec magic.
		rel := "./" + strings.TrimPrefix(entries[i].Path, prefix)
		if entries[i].Kind == filebrowser.Directory {
			rel += "/"
		}
		lookup[rel] = i
		input.WriteString(rel)
		input.WriteByte(0)
	}
	err := readGit(ctx, filepath.Join(p.root.Name(), dir), strings.NewReader(input.String()), func(r io.Reader) error {
		return scanPaths(r, func(rel string) error {
			if i, ok := lookup[rel]; ok {
				entries[i].Ignored = true
			}
			return nil
		})
	}, checkIgnore, zeroTerminated, stdinPaths)
	if !errors.Is(err, review.ErrNotRepository) && !errors.Is(err, review.ErrGitUnavailable) {
		return err
	}
	return p.markFallbackIgnored(ctx, entries, dir, indexes)
}

// markFallbackIgnored reads local patterns once per ancestor and observes excluded parents.
func (p projectRoot) markFallbackIgnored(
	ctx context.Context,
	entries []filebrowser.Entry,
	root string,
	indexes []int,
) error {
	patterns := make(map[string][]gitignore.Pattern)
	for _, i := range indexes {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := &entries[i]
		var inherited []gitignore.Pattern
		parts := strings.Split(entry.Path, "/")
		start := 0
		if root != "." {
			start = strings.Count(root, "/") + 1
		}
		for depth := start; depth < len(parts); depth++ {
			dir := path.Join(append([]string{"."}, parts[:depth]...)...)
			current, ok := patterns[dir]
			if !ok {
				var err error
				current, err = p.patterns(dir, inherited)
				if err != nil {
					return err
				}
				patterns[dir] = current
			}
			inherited = current
			if gitignore.NewMatcher(current).
				Match(parts[:depth+1], depth+1 < len(parts) || entry.Kind == filebrowser.Directory) {
				entry.Ignored = true
				break
			}
		}
	}
	return nil
}

package projectdir

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Mention navigation prefixes distinguish project paths and explicit host traversal.
const (
	projectPrefix = "./"
	parentPrefix  = "../"
)

// Search resolves explicit composer navigation or ranks project candidates.
func (s *Review) Search(ctx context.Context, cwd, query string, limit int) (workbench.MentionResult, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := s.directory(cwd); err != nil {
		return workbench.MentionResult{}, err
	}
	limit = max(0, min(limit, completionLimit))
	switch {
	case query == "~":
		return s.mentionShortcut(s.browser.HomePath(), query, homePrefix, limit)
	case query == "..":
		return s.mentionShortcut(filepath.Dir(cwd), query, parentPrefix, limit)
	case strings.HasPrefix(query, homePrefix), strings.HasPrefix(query, parentPrefix), strings.HasPrefix(query, "/"):
		return s.hostMentions(ctx, cwd, query, limit)
	case strings.Contains(query, "/"):
		result, direct, err := s.projectMentions(ctx, cwd, query, limit)
		if direct || err != nil {
			return result, err
		}
	}
	result, err := s.browser.SearchProjectFiles(ctx, cwd, query, false, limit)
	if err != nil {
		return workbench.MentionResult{}, mentionPathError(err)
	}
	return mentionEntries(result.Entries, "", "", result.Truncated), nil
}

// mentionShortcut suggests a host navigation prefix without requiring a directory listing.
func (s *Review) mentionShortcut(absPath, name, nav string, limit int) (workbench.MentionResult, error) {
	if absPath == "" {
		return emptyMentions(), nil
	}
	if s.browser.files.IsDenied(absPath) {
		return workbench.MentionResult{}, review.ErrProtected
	}
	if limit == 0 {
		return workbench.MentionResult{
			Entries:   []workbench.MentionEntry{},
			Truncated: true,
		}, nil
	}
	entry := workbench.MentionEntry{
		AbsPath: absPath,
		NavPath: mo.Some(nav),
		Name:    name,
		Parent:  "",
		IsDir:   true,
	}
	return workbench.MentionResult{
		Entries:   []workbench.MentionEntry{entry},
		Truncated: false,
	}, nil
}

// hostMentions completes an explicitly host-scoped path, retaining the user's navigation prefix.
func (s *Review) hostMentions(ctx context.Context, cwd, query string, limit int) (workbench.MentionResult, error) {
	dir, fragment := splitMentionPath(query)
	if strings.HasPrefix(dir, homePrefix) && s.browser.HomePath() == "" {
		return emptyMentions(), nil
	}
	raw := dir
	if strings.HasPrefix(dir, parentPrefix) {
		raw = strings.TrimSuffix(cwd, "/") + "/" + dir
	}
	raw, err := s.browser.expandHostPath(raw)
	if unavailableMentionPath(err) {
		return emptyMentions(), nil
	}
	if err != nil {
		return workbench.MentionResult{}, err
	}
	physical, display, traversal, err := s.browser.hostDirectory(raw)
	if unavailableMentionPath(err) {
		return emptyMentions(), nil
	}
	if err != nil {
		return workbench.MentionResult{}, mentionPathError(err)
	}
	entries, err := s.browser.readHostEntries(
		ctx, physical, display, traversal, strings.HasPrefix(fragment, "."), false, fragment,
	)
	if err != nil {
		return workbench.MentionResult{}, mentionPathError(err)
	}
	return mentionEntries(entries[:min(len(entries), limit)], dir, dir, len(entries) > limit), nil
}

// projectMentions distinguishes an explicit empty folder from a query requiring ranked fallback.
func (s *Review) projectMentions(
	ctx context.Context,
	cwd, query string,
	limit int,
) (workbench.MentionResult, bool, error) {
	dir, fragment := splitMentionPath(query)
	explicit := strings.HasPrefix(dir, projectPrefix)
	rel := strings.TrimSuffix(strings.TrimPrefix(dir, projectPrefix), "/")
	if slices.Contains(strings.Split(rel, "/"), "..") {
		return emptyMentions(), true, nil
	}
	listing, err := s.browser.projectTree(ctx, cwd, rel, false, fragment, limit)
	if unavailableMentionPath(err) {
		return emptyMentions(), explicit, nil
	}
	if err != nil {
		return workbench.MentionResult{}, false, mentionPathError(err)
	}
	if fragment != "" && len(listing.Entries) == 0 && !listing.Truncated {
		return emptyMentions(), false, nil
	}
	return mentionEntries(listing.Entries, "", dir, listing.Truncated), true, nil
}

// splitMentionPath retains the final slash in the directory prefix.
func splitMentionPath(query string) (directory, fragment string) {
	split := strings.LastIndexByte(query, '/') + 1
	return query[:split], query[split:]
}

// unavailableMentionPath reports a query that does not name a browsable directory.
func unavailableMentionPath(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, filebrowser.ErrNotDirectory) ||
		errors.Is(err, filebrowser.ErrInvalidPath) || errors.Is(err, filebrowser.ErrNotRegular)
}

// mentionPathError preserves errors while translating path policy to the review contract.
func mentionPathError(err error) error {
	if errors.Is(err, filebrowser.ErrProtected) {
		return errors.Join(review.ErrProtected, err)
	}
	return err
}

// emptyMentions represents a successful completion with no candidates.
func emptyMentions() workbench.MentionResult {
	return workbench.MentionResult{
		Entries:   []workbench.MentionEntry{},
		Truncated: false,
	}
}

// mentionEntries preserves the navigation spelling without changing absolute reference paths.
func mentionEntries(entries []filebrowser.Entry, parentHint, navPrefix string, truncated bool) workbench.MentionResult {
	result := make([]workbench.MentionEntry, 0, len(entries))
	for _, entry := range entries {
		isDir := entry.Kind == filebrowser.Directory
		parent := parentHint
		if parent == "" {
			if dir, _ := splitMentionPath(entry.Path); dir != "" {
				parent = dir
			}
		}
		nav := mo.None[string]()
		if isDir {
			prefix := entry.Path
			if navPrefix != "" {
				prefix = navPrefix + entry.Name
			}
			nav = mo.Some(prefix + "/")
		}
		result = append(result, workbench.MentionEntry{
			AbsPath: entry.AbsPath,
			NavPath: nav,
			Name:    entry.Name,
			Parent:  parent,
			IsDir:   isDir,
		})
	}
	return workbench.MentionResult{
		Entries:   result,
		Truncated: truncated,
	}
}

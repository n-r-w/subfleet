package projectdir

import (
	"context"
	"errors"
	"path"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
)

// Workbench decoration markers are independent of porcelain record encoding.
const (
	markerUntracked = "U"
	markerAdded     = "A"
	markerModified  = "M"
	markerRenamed   = "R"
	markerConflict  = "!"
	folderConflict  = "conflict"
	folderModified  = "modified"
	folderAdded     = "added"
)

// DecorateProjectFiles applies Files admission before projecting bounded Git metadata for visible entries.
func (s *Browser) DecorateProjectFiles(
	ctx context.Context,
	root string,
	paths []string,
) (_ filebrowser.Decorations, err error) {
	result := filebrowser.Decorations{
		Entries:    make(map[string]filebrowser.Decoration),
		Restricted: false,
		Error:      "",
	}
	base, err := s.openProject(root)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, base.root.Close()) }()
	entries, restricted, err := base.decorationEntries(paths)
	result.Restricted = restricted
	if err != nil || len(entries) == 0 {
		return result, err
	}
	adapter := &Review{browser: s}
	checkout, err := adapter.Worktree(ctx, root)
	if errors.Is(err, review.ErrNotRepository) {
		return result, nil
	}
	if err != nil {
		result.Error = err.Error()
		return result, ctx.Err()
	}
	if !workspace.ContainsPath(checkout, root) {
		result.Error = review.ErrStale.Error()
		return result, nil
	}
	status, _, _, err := adapter.readStatus(ctx, checkout, mo.None[string](), false)
	if err != nil {
		result.Error = err.Error()
		return result, ctx.Err()
	}
	result.Restricted = result.Restricted || status.Restricted
	if ignoreErr := base.markIgnored(ctx, entries); ignoreErr != nil {
		result.Error = ignoreErr.Error()
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
	}
	return fillDecorations(result, checkout, entries, status.Files), nil
}

// decorationEntries admits only existing visible files and directories under the Files policy.
func (p projectRoot) decorationEntries(paths []string) (entries []filebrowser.Entry, restricted bool, err error) {
	entries = make([]filebrowser.Entry, 0, len(paths))
	for _, rel := range paths {
		if !validProjectPath(rel) {
			return nil, restricted, filebrowser.ErrInvalidPath
		}
		info, statErr := p.stat(rel)
		if unavailableEntry(statErr) {
			restricted = restricted || errors.Is(statErr, filebrowser.ErrProtected)
			continue
		}
		if statErr != nil {
			return nil, restricted, statErr
		}
		if info.IsDir() || info.Mode().IsRegular() {
			entries = append(entries, browserEntry(info.Name(), rel, filepath.Join(p.root.Name(), rel), info))
		}
	}
	return entries, restricted, nil
}

// fillDecorations folds porcelain sides and rename sources without sizing objects or reading patch text.
func fillDecorations(
	result filebrowser.Decorations,
	checkout string,
	entries []filebrowser.Entry,
	changes []review.Change,
) filebrowser.Decorations {
	markers, folders := decorationMarkers(changes)
	for _, entry := range entries {
		rel, err := filepath.Rel(checkout, entry.AbsPath)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if entry.Kind == filebrowser.Directory {
			result.Entries[entry.Path] = filebrowser.Decoration{
				Status:       "",
				FolderStatus: folders[rel],
				Ignored:      entry.Ignored && folders[rel] == "",
			}
		} else {
			marker := markers[rel]
			result.Entries[entry.Path] = filebrowser.Decoration{
				Status:       marker,
				FolderStatus: "",
				Ignored:      entry.Ignored && marker == "",
			}
		}
	}
	return result
}

// decorationMarkers folds descendant states, preserving the staged deletion of an untracked replacement.
func decorationMarkers(changes []review.Change) (files, folders map[string]string) {
	files, folders = make(map[string]string), make(map[string]string)
	for i := range changes {
		change := &changes[i]
		file, folder := decorationMarker(change)
		files[change.Path] = file
		markAncestors(folders, change.Path, folder)
		if original, ok := change.Original.Get(); ok {
			markAncestors(folders, original, folder)
		}
	}
	return files, folders
}

// decorationMarker chooses the file and ancestor markers independently from both porcelain sides.
func decorationMarker(change *review.Change) (file, folder string) {
	index, worktree := change.Index.Status, change.Worktree.Status
	switch {
	case change.Preview == review.Conflict:
		return markerConflict, folderConflict
	case index == deleted && worktree == untracked:
		return markerUntracked, folderModified
	case index == markerRenamed || worktree == markerRenamed:
		return markerRenamed, folderModified
	case modifiedSide(index) || modifiedSide(worktree):
		return markerModified, folderModified
	case index == markerAdded || worktree == markerAdded:
		return markerAdded, folderAdded
	case worktree == untracked:
		return markerUntracked, folderAdded
	default:
		return "", ""
	}
}

// modifiedSide groups type changes and deletions with ordinary modifications.
func modifiedSide(status string) bool {
	const typeChange = "T"
	return status == markerModified || status == deleted || status == typeChange
}

// markAncestors retains conflict over modified over added, even for collapsed directories.
func markAncestors(folders map[string]string, file, status string) {
	if status == "" {
		return
	}
	for folder := path.Dir(file); folder != "."; folder = path.Dir(folder) {
		previous := folders[folder]
		if previous == "" || status == folderConflict || (status == folderModified && previous == folderAdded) {
			folders[folder] = status
		}
	}
}

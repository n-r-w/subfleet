package web

import (
	"errors"

	"github.com/samber/mo"
)

// Browser failures distinguish task availability from path and filesystem failures.
var (
	ErrBrowserInvalidInput       = errors.New("invalid browser input")
	ErrBrowserNoWorkingDirectory = errors.New("task has no registered working directory")
	ErrBrowserMissingDirectory   = errors.New("working directory is unavailable")
	ErrBrowserStaleCheckout      = errors.New("working directory has changed")
	ErrBrowserProtectedPath      = errors.New("protected path")
	ErrBrowserNotFound           = errors.New("path not found")
	ErrBrowserNotDirectory       = errors.New("not a directory")
	ErrBrowserPermissionDenied   = errors.New("permission denied")
)

// FileEntryKind distinguishes selectable files from navigable directories.
type FileEntryKind string

// File and directory entry kinds.
const (
	FileEntryFile FileEntryKind = "file"
	FileEntryDir  FileEntryKind = "dir"
)

// FileBrowserEntry describes one candidate for navigation or opening.
type FileBrowserEntry struct {
	Name    string           // Basename displayed in the listing.
	Path    string           // Navigation path in the requested scope.
	AbsPath string           // Absolute host path for references.
	Kind    FileEntryKind    // Entry category.
	Ignored bool             // Git ignores this entry.
	Size    mo.Option[int64] // Size of a regular file, when known.
}

// ProjectTreeResult describes an immediate listing anchored to a verified directory.
type ProjectTreeResult struct {
	RootPath  string             // Verified checkout or task directory.
	Path      string             // Listed directory relative to the root.
	Entries   []FileBrowserEntry // Immediate children.
	Truncated bool               // Additional entries were omitted.
}

// ProjectSearchResult contains ranked matches in a verified directory.
type ProjectSearchResult struct {
	RootPath  string             // Verified checkout or task directory.
	Entries   []FileBrowserEntry // Ranked matches.
	Truncated bool               // Additional matches may be available.
}

// HostEntriesResult contains a single folder listing with navigation metadata.
type HostEntriesResult struct {
	Path       string             // Displayed absolute directory.
	ParentPath mo.Option[string]  // Parent navigation path, absent at root.
	IsRoot     bool               // Whether the displayed directory is the root.
	HomePath   string             // Daemon user's home directory.
	Entries    []FileBrowserEntry // Matching immediate children.
	Truncated  bool               // Additional entries were omitted.
}

// OpenFileScope selects how a file browser path is resolved.
type OpenFileScope string

// Project and host admission boundaries.
const (
	OpenFileProject OpenFileScope = "project"
	OpenFileHost    OpenFileScope = "host"
)

// FileBrowserTarget selects the owner and checkout for a browser request.
type FileBrowserTarget struct {
	Kind       TargetKind        // Whether the directory belongs to a task or registered project.
	TaskID     string            // Task owning a chat request.
	ProjectKey string            // Registered project owning a Project View request.
	WorktreeID mo.Option[string] // Linked checkout instead of the project's main directory.
}

// Origin returns the file-grant identity of the selected owner, regardless of checkout.
func (t FileBrowserTarget) Origin() FileOrigin {
	if t.Kind == TargetKindProject {
		return FileOrigin{
			Kind: FileOriginProject,
			ID:   t.ProjectKey,
		}
	}
	return FileOrigin{
		Kind: FileOriginTask,
		ID:   t.TaskID,
	}
}

// taskFileBrowserTarget selects a task's verified working directory.
func taskFileBrowserTarget(id string) FileBrowserTarget {
	return FileBrowserTarget{
		Kind:       TargetKindTask,
		TaskID:     id,
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}
}

// projectFileBrowserTarget validates the same project selector used by Changes and Terminal.
func projectFileBrowserTarget(key string, worktree *string) (FileBrowserTarget, error) {
	target, err := projectReviewTarget(key, worktree)
	if err != nil {
		return FileBrowserTarget{}, err
	}
	return FileBrowserTarget{
		Kind:       target.Kind,
		TaskID:     "",
		ProjectKey: target.ProjectKey,
		WorktreeID: target.WorktreeID,
	}, nil
}

// OpenBrowserFileRequest opens a path and attributes its grant to its selected owner.
type OpenBrowserFileRequest struct {
	Target FileBrowserTarget // Owner and optional checkout for resolving the file.
	Scope  OpenFileScope     // Project or host resolution boundary.
	Path   string            // Path within the specified scope.
}

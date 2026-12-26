package web

import (
	"errors"

	"github.com/samber/mo"
)

// Browser failures distinguish task availability from path and filesystem failures.
var (
	ErrBrowserInvalidInput       = errors.New("invalid browser input")
	ErrBrowserNoWorkingDirectory = errors.New("task has no registered working directory")
	ErrBrowserMissingDirectory   = errors.New("task working directory is unavailable")
	ErrBrowserStaleCheckout      = errors.New("task working directory has changed")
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
	RootPath  string             // Verified task directory.
	Path      string             // Listed directory relative to the root.
	Entries   []FileBrowserEntry // Immediate children.
	Truncated bool               // Additional entries were omitted.
}

// ProjectSearchResult contains ranked matches in a verified task directory.
type ProjectSearchResult struct {
	RootPath  string             // Verified task directory.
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

// OpenBrowserFileRequest opens a path and attributes its grant to a task.
type OpenBrowserFileRequest struct {
	TaskID string        // Task owning the resulting grant.
	Scope  OpenFileScope // Project or host resolution boundary.
	Path   string        // Path within the specified scope.
}

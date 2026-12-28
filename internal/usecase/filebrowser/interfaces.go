// Package filebrowser coordinates task-anchored and host file discovery.
package filebrowser

import (
	"context"
	"errors"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=filebrowser -build_constraint=!integration

// Path errors distinguish invalid input from an inadmissible or unavailable target.
var (
	ErrInvalidPath  = errors.New("invalid path")
	ErrNotDirectory = errors.New("not a directory")
	ErrNotRegular   = errors.New("not a regular project file")
	ErrProtected    = errors.New("protected path")
)

// Workspaces supplies existence and directory verification for supported workspace owners.
type Workspaces interface {
	// ResolveTaskDirectory verifies the recorded directory of a visible task.
	ResolveTaskDirectory(ctx context.Context, taskID string) (string, error)
	// TaskExists reports whether a task is visible.
	TaskExists(ctx context.Context, taskID string) (bool, error)
	// ProjectExists reports whether a project is registered.
	ProjectExists(ctx context.Context, projectKey string) (bool, error)
	// ResolveProjectCheckoutDirectory verifies the selected checkout of a registered project.
	ResolveProjectCheckoutDirectory(
		ctx context.Context,
		projectKey string,
		worktreeID mo.Option[string],
	) (string, error)
}

// BrowserFS reads project and host paths under their respective policies.
type BrowserFS interface {
	ListProjectTree(ctx context.Context, root, relPath string, includeIgnored bool) (TreeListing, error)
	SearchProjectFiles(ctx context.Context, root, query string, includeIgnored bool, limit int) (SearchListing, error)
	ValidateProjectFile(ctx context.Context, root, relPath string) (string, error)
	ListHostEntries(
		ctx context.Context,
		rawPath string,
		showHidden, dirsOnly bool,
		prefix mo.Option[string],
	) (HostListing, error)
	ResolveHostPath(rawPath string) (string, error)
}

// EntryKind identifies a directory or a regular file.
type EntryKind string

// Browsable entry kinds.
const (
	File      EntryKind = "file"
	Directory EntryKind = "dir"
)

// Entry describes a file or directory within the requested scope.
type Entry struct {
	Name    string           // Displayed basename.
	Path    string           // Navigation path relative to the project or absolute on the host.
	AbsPath string           // Absolute reference path.
	Kind    EntryKind        // File or directory.
	Ignored bool             // Git ignores this project entry.
	Size    mo.Option[int64] // Regular file size.
}

// TreeListing describes one immediate project directory.
type TreeListing struct {
	RootPath  string  // Verified task directory.
	Path      string  // Requested directory within the project.
	Entries   []Entry // Visible immediate children.
	Truncated bool    // Additional children were omitted.
}

// SearchListing describes ranked project matches.
type SearchListing struct {
	RootPath  string  // Verified task directory.
	Entries   []Entry // Ranked matches.
	Truncated bool    // Search bounds may have omitted results.
}

// HostListing describes one immediate host directory.
type HostListing struct {
	Path       string            // Display path.
	ParentPath mo.Option[string] // Parent navigation path.
	IsRoot     bool              // Whether the display path is the filesystem root.
	HomePath   string            // Daemon user's home directory.
	Entries    []Entry           // Visible immediate children.
	Truncated  bool              // Additional children were omitted.
}

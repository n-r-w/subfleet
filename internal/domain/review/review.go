// Package review describes a read-only comparison of one Git checkout.
package review

import (
	"errors"

	"github.com/samber/mo"
)

// Review failures are distinct from a successful clean checkout.
var (
	ErrUnknownDirectory = errors.New("no recorded physical directory")
	ErrMissingDirectory = errors.New("workspace directory is missing")
	ErrGitUnavailable   = errors.New("cannot run Git")
	ErrNotRepository    = errors.New("not a Git repository")
	ErrStale            = errors.New("checkout or changed path is no longer current")
	ErrProtected        = errors.New("protected workspace path")
)

// MaxPreviewBlobBytes bounds each side of a textual comparison.
const MaxPreviewBlobBytes = 1 << 20

// Preview is the availability of the file's comparison.
type Preview string

// Preview states distinguish unsupported content from a missing change.
const (
	Text         Preview = "text"
	Binary       Preview = "binary"
	Oversized    Preview = "oversized"
	Conflict     Preview = "conflict"
	Submodule    Preview = "submodule"
	Inaccessible Preview = "inaccessible"
)

// Lines counts changes relative to one baseline, never a sum across layers.
type Lines struct {
	// Added is the number of added lines; Removed is the number of deleted lines.
	Added, Removed int
}

// Layer pairs a Git status flag with its optional line counts.
type Layer struct {
	// Status is the Git status code for this layer (index or worktree).
	Status string
	// Lines holds line delta counts when available for a text diff.
	Lines mo.Option[Lines]
}

// Change describes one destination, including both sides of a mixed edit.
type Change struct {
	// Path is the workspace-relative destination path of the changed entry.
	Path string
	// Original holds the source path for renames or copies.
	Original mo.Option[string]
	// Index holds staged changes; Worktree holds unstaged working-tree changes.
	Index, Worktree Layer
	// Preview classifies whether a textual diff can be displayed.
	Preview Preview
	// Diagnostic explains why a preview is unavailable or restricted.
	Diagnostic string
}

// Status identifies the physical checkout. An absent branch means detached HEAD.
type Status struct {
	// Root is the canonical filesystem path of the repository root.
	Root string
	// Branch holds the active branch name, or None when HEAD is detached.
	Branch mo.Option[string]
	// Unborn reports that the repository has no initial commit yet.
	Unborn bool
	// Files lists changed entries relative to HEAD and the index.
	Files []Change
	// Restricted means protected paths were omitted; an empty set does not establish a clean checkout.
	Restricted bool
}

// Diff contains separate HEAD-to-index and index-to-worktree patches.
type Diff struct {
	// File describes the entry metadata and preview classification.
	File Change
	// Index holds the staged HEAD-to-index unified diff; Worktree holds the index-to-worktree diff.
	Index, Worktree string
}

// DiffContents holds the bounded text on each side of one comparison.
type DiffContents struct {
	// Preview identifies the kind of content available.
	Preview Preview
	// Diagnostic explains why textual sides could not be returned.
	Diagnostic mo.Option[string]
	// OldName is the path of the before side, when present.
	OldName mo.Option[string]
	// OldContent is the before text, including an empty file when present.
	OldContent mo.Option[string]
	// NewName is the path of the after side, when present.
	NewName mo.Option[string]
	// NewContent is the after text, including an empty file when present.
	NewContent mo.Option[string]
}

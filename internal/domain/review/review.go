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
	Added, Removed int
}

// Layer pairs a Git status flag with its optional line counts.
type Layer struct {
	Status string
	Lines  mo.Option[Lines]
}

// Change describes one destination, including both sides of a mixed edit.
type Change struct {
	Path            string
	Original        mo.Option[string]
	Index, Worktree Layer
	Preview         Preview
	Diagnostic      string
}

// Status identifies the physical checkout. An absent branch means detached HEAD.
type Status struct {
	Root   string
	Branch mo.Option[string]
	Unborn bool
	Files  []Change
	// Restricted means protected paths were omitted; an empty set does not establish a clean checkout.
	Restricted bool
}

// Diff contains separate HEAD-to-index and index-to-worktree patches.
type Diff struct {
	File            Change
	Index, Worktree string
}

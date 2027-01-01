// Package codenav coordinates revision-bound navigation and admitted file grants.
package codenav

import (
	"context"
	"errors"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=mocks/interfaces_mock.go -package=mocks -build_constraint=!integration

// Access verifies the document and its owner before any analysis.
type Access interface {
	// OpenNavigation opens either a grant or a working-tree file.
	OpenNavigation(ctx context.Context, selection Selection) (Source, error)
}

// Selection carries only file identity and checkout assertions.
type Selection struct {
	Token        string            // Viewer grant, exclusive of checkout fields.
	TaskID       string            // Parent task for task reviews.
	SessionID    mo.Option[string] // Selected member checkout.
	ProjectKey   string            // Registered project for project reviews.
	WorktreeID   mo.Option[string] // Selected linked checkout.
	WorktreePath mo.Option[string] // Live checkout selected by physical path.
	Root         string            // Expected Git top level.
	Path         string            // Relative working-tree file.
}

// Source binds a disk snapshot to the authorized workspace.
type Source struct {
	Root  string    // Verified checkout, empty for an unscoped host grant.
	Path  string    // Canonical source path.
	Raw   string    // Exact disk text including any BOM and original line endings.
	Files Workspace // File policy for this request.
}

// Snapshot binds logical text to its admitted physical file.
type Snapshot struct {
	Path string // Physical document identity.
	Text string // Normalized logical text.
}

// ErrFileTooLarge identifies an admitted dependency beyond the source preview limit.
var ErrFileTooLarge = errors.New("navigation source exceeds the preview limit")

// Files supplies only admitted inputs to language engines.
type Files interface {
	// Paths lists absolute candidates and whether discovery was truncated.
	Paths(ctx context.Context) ([]string, bool, error)
	// Read returns logical text for an individually admitted path.
	// ErrFileTooLarge preserves only the admitted physical path for language filtering.
	Read(ctx context.Context, path string) (Snapshot, error)
}

// Workspace permits issuing targets in the source's admission context.
type Workspace interface {
	Files
	// Grant rechecks the opening route and issues a grant only for the expected physical file.
	Grant(ctx context.Context, openingPath, physicalPath string) (Target, error)
}

// Target carries the admitted identity of a result file.
type Target struct {
	Text        string // Logical text from final admission.
	Token       string // Viewer grant.
	DisplayPath string // Human-readable path label.
	ReadOnly    bool   // External files cannot be saved through this grant.
}

// Engine resolves occurrences independently of transport and grant issuance.
type Engine interface {
	// Navigate analyzes the supplied snapshot, including unsaved edits.
	Navigate(ctx context.Context, q Query) (Result, error)
}

// Query uses logical LF text and zero-based UTF-16 positions.
type Query struct {
	Root       string // Verified checkout when available.
	Path       string // Absolute active path.
	Text       string // Active revision, overriding disk for this request.
	Line       int    // Logical line.
	Character  int    // UTF-16 column.
	References bool   // Find uses rather than declarations.
	Files      Files  // Admitted neighboring documents.
}

// Result holds candidates pending final admission.
type Result struct {
	Unavailable bool       // No supported analysis for this document.
	Truncated   bool       // A work or output limit was reached.
	Locations   []Location // Unique matches in display order.
}

// Location is a half-open range in logical UTF-16 coordinates.
type Location struct {
	Path         string // Physical location identity.
	OpeningPath  string // Admitted spelling to recheck.
	Line         int    // Start line.
	Character    int    // Start column.
	EndLine      int    // End line.
	EndCharacter int    // Exclusive end column.
}

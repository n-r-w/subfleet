package web

import (
	"context"

	"github.com/samber/mo"
)

// CodeNavigationUsecase resolves symbol locations in an admitted source revision.
type CodeNavigationUsecase interface {
	// NavigateCode finds definitions or references at a UTF-16 position.
	NavigateCode(ctx context.Context, cmd CodeNavigationCommand) (CodeNavigationResult, error)
}

// CodeNavigationCommand selects either a file token or a live checkout document.
type CodeNavigationCommand struct {
	Token        string            // Opaque file grant for viewer requests.
	Target       ReviewTarget      // Checkout owner and optional session or worktree.
	Root         string            // Expected checkout root.
	Path         string            // Checkout-relative working path.
	Line         int               // Zero-based logical line.
	Character    int               // Zero-based UTF-16 column.
	ExpectedHash mo.Option[string] // Disk hash for clean buffers.
	Content      mo.Option[string] // Logical text for dirty buffers.
	References   bool              // Find uses rather than definitions.
}

// CodeNavigationResult distinguishes unavailable analysis from zero matches.
type CodeNavigationResult struct {
	Unavailable bool                     // No supported analysis for this document.
	Truncated   bool                     // The lookup reached a bound.
	Locations   []CodeNavigationLocation // Admitted results in display order.
}

// CodeNavigationLocation describes a range and how to open it.
type CodeNavigationLocation struct {
	Token        string            // Opaque grant for the target.
	Path         string            // Admitted absolute path.
	DisplayPath  string            // Label relative to the checkout where possible.
	Line         int               // Zero-based start line.
	Character    int               // UTF-16 start column.
	EndLine      int               // Zero-based final line.
	EndCharacter int               // Exclusive UTF-16 end column.
	SameFile     bool              // Reveal in place in the active buffer.
	ReadOnly     bool              // The grant does not permit saving.
	Preview      mo.Option[string] // Bounded reference line.
	Before       []string          // Source lines preceding a reference.
	After        []string          // Source lines following a reference.
	PreviewStart int               // UTF-16 column of the preview's first character.
}

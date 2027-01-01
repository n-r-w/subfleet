package liveworkspace

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=liveworkspace -build_constraint=!integration

// BrowserOwnerResolver admits watch targets under existing Files ownership and access rules.
type BrowserOwnerResolver interface {
	// ResolveBrowserWatch verifies an interest and returns its physical watch scope.
	ResolveBrowserWatch(context.Context, web.MonitorInterest) (WatchBinding, error)
}

// FileGrantResolver admits monitoring under an existing, unrenewed grant.
type FileGrantResolver interface {
	// ResolveGrantWatch looks up an existing grant without extending expiry.
	ResolveGrantWatch(context.Context, string) (WatchBinding, error)
	// LookupGrantLease reads only cache metadata, with no workspace I/O or renewal.
	LookupGrantLease(string) (GrantLease, bool)
}

// GrantLease is authorization metadata retained independently of native coverage.
type GrantLease struct {
	// Expires is the current deadline recorded by the grant store.
	Expires time.Time
	// Owner identifies the linked checkout associated with the grant, if any.
	Owner mo.Option[GrantOwner]
}

// ReviewOwner selects a task origin or a registered project checkout for observation.
type ReviewOwner struct {
	// TaskID identifies the visible task for a task watch.
	TaskID string
	// SessionID selects a member instead of the task origin.
	SessionID mo.Option[string]
	// ProjectKey identifies a project instead of a task.
	ProjectKey mo.Option[string]
	// WorktreeID selects a linked checkout instead of the main project.
	WorktreeID mo.Option[string]
	// WorktreePath selects a verified physical checkout.
	WorktreePath mo.Option[string]
}

// ReviewOwnerResolver authorizes the selected review workspace.
type ReviewOwnerResolver interface {
	// ResolveWorktreeInventoryRoot authorizes a live repository anchor.
	ResolveWorktreeInventoryRoot(context.Context, ReviewOwner) (string, error)
	// ResolveCheckoutIdentityDir authorizes the active physical directory.
	ResolveCheckoutIdentityDir(context.Context, ReviewOwner) (string, error)
	// ResolveReviewWatch returns the verified Git worktree root.
	ResolveReviewWatch(context.Context, ReviewOwner) (string, error)
}

// CheckoutRowResolver authorizes a registered checkout independently of sibling rows.
type CheckoutRowResolver interface {
	// ResolveCheckoutWatch returns the registered and verified Git worktree root.
	ResolveCheckoutWatch(context.Context, web.MonitorInterest) (string, error)
}

// GitMetadataResolver supplies watchable Git sources and pure subtree pruning policy.
type GitMetadataResolver interface {
	// ResolveWorktreeInventoryWatch binds the optional linked checkout registry.
	ResolveWorktreeInventoryWatch(context.Context, string) (WatchBinding, error)
	// ResolveCheckoutIdentityWatch binds a checkout directory and optional private HEAD.
	ResolveCheckoutIdentityWatch(context.Context, string) ([]WatchBinding, error)
	// ResolveGitWatch finds worktree data and permitted private or shared Git controls.
	ResolveGitWatch(context.Context, string) ([]WatchBinding, error)
}

// GitHintSource batches completed Git writes independently of registry invalidations.
type GitHintSource interface {
	// GitHintWake wakes the daemon's workspace monitor.
	GitHintWake() <-chan struct{}
	// TakeGitHints drains distinct roots, or reports that all active Git interests must reconcile.
	TakeGitHints() (roots []string, overflow bool)
}

// RemovalSource carries committed owner removals, never native disappearance.
type RemovalSource interface {
	// RemovalWake wakes the daemon's workspace monitor.
	RemovalWake() <-chan struct{}
	// TakeRemovals drains committed identities or reports a loss requiring reconnect.
	TakeRemovals() (items []web.MonitorRemoved, overflow bool)
}

// GrantInvalidationSource notifies the monitor when cached grant authorization ends.
type GrantInvalidationSource interface {
	// GrantWake notifies the monitor of token invalidation.
	GrantWake() <-chan struct{}
	// TakeInvalidatedGrants drains invalidated tokens or reports overflow.
	TakeInvalidatedGrants() (tokens []string, overflow bool)
}

// WatchInventoryRole identifies narrow bindings that require topology reconciliation.
type WatchInventoryRole uint8

// Native coverage policies for checkout observation.
const (
	// WatchInventoryNone uses ordinary repair.
	WatchInventoryNone WatchInventoryRole = iota
	// WatchInventoryOptionalChild observes the existing worktrees directory.
	WatchInventoryOptionalChild
	// WatchInventoryAbsentParent observes creation of the first linked checkout.
	WatchInventoryAbsentParent
	// WatchInventoryCheckoutDir verifies that a selected directory still exists.
	WatchInventoryCheckoutDir
)

// WatchBinding is a validated physical path with a specific observation extent.
type WatchBinding struct {
	// InventoryRole determines how native loss affects logical coverage.
	InventoryRole WatchInventoryRole
	// Path is a canonical physical path admitted by the owning use case.
	Path string
	// Mode limits how much of the path is observed.
	Mode WatchMode
	// SkipDir is a pure, nonblocking pruning predicate for recursive data.
	SkipDir func(string) bool
	// Hint optionally classifies observed paths without filesystem or Git calls.
	Hint func(string) BindingHint
	// Expires is the optional deadline for a grant-backed binding.
	Expires mo.Option[time.Time]
	// GrantOwner supplies a linked checkout identity when a token alone was the demand selector.
	GrantOwner mo.Option[GrantOwner]
}

// GrantOwner identifies the registered linked checkout that bound a browser grant.
type GrantOwner struct {
	// ProjectKey identifies the containing registered project.
	ProjectKey string
	// WorktreeID identifies the checkout selected at issuance.
	WorktreeID string
}

// BindingHint classifies a native path relative to the owning projection.
type BindingHint uint8

// Hint classifications run against an immutable registration policy.
const (
	IgnoreHint BindingHint = iota
	DirtyHint
	RecheckHint
)

// Timer cancels a scheduled callback without waiting for it to complete.
type Timer interface {
	// Stop prevents the callback when it has not started yet.
	Stop() bool
}

// Clock makes grace, coalescing, and retries independent of wall-clock tests.
type Clock struct {
	// Now reads the current time.
	Now func() time.Time
	// AfterFunc starts a single-use timer.
	AfterFunc func(time.Duration, func()) Timer
}

// WallClock supplies runtime time and timer operations.
func WallClock() Clock {
	return Clock{
		Now: time.Now,
		AfterFunc: func(after time.Duration, f func()) Timer {
			return time.AfterFunc(after, f)
		},
	}
}

// Package gitops coordinates operations on an authorized Git checkout.
package gitops

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=gitops -build_constraint=!integration

// AuthorizedCheckout identifies the verified live checkout and its optional bindings.
type AuthorizedCheckout struct {
	Root            string            // Canonical, physical checkout root.
	ProjectKey      mo.Option[string] // Registry identity for project-scoped preferences.
	WorktreeBaseRef mo.Option[string] // Base ref recorded for the matched worktree.
}

// CheckoutAuthTarget identifies the selected owner and expected root for authorization.
type CheckoutAuthTarget struct {
	TaskID       mo.Option[string] // Owning task for chat operations.
	SessionID    mo.Option[string] // Selected task member, if any.
	ProjectKey   mo.Option[string] // Registered owner for project operations.
	WorktreeID   mo.Option[string] // Selected linked checkout of the registered project, if any.
	ExpectedRoot string            // Caller-observed Git top level; never used to locate the checkout.
}

// CheckoutAuthorizer verifies that the declared owner admits operations on the expected checkout.
type CheckoutAuthorizer interface {
	// AuthorizeCheckout resolves the live checkout and checks its root against the request.
	AuthorizeCheckout(ctx context.Context, target CheckoutAuthTarget) (AuthorizedCheckout, error)
}

// PushParams pins the remote destination and any reviewed lease to a checkout.
type PushParams struct {
	Root                string            // Verified checkout root.
	Remote              string            // Configured destination remote.
	DestinationBranch   string            // Branch name on the destination remote.
	SetUpstream         bool              // Establish tracking after publishing.
	ForceWithLease      bool              // Permit a non-fast-forward push only with the supplied lease.
	ExpectedUpstreamOID mo.Option[string] // Expected destination tip for a lease push.
}

// GitExecutor inspects refs and runs local Git operations on a verified checkout.
type GitExecutor interface {
	// InspectState reads current branch, index, and comparison state without contacting a remote.
	InspectState(
		ctx context.Context,
		root string,
		requestedBase, worktreeBase mo.Option[string],
	) (gitops.CheckoutState, error)
	// RemoteURL reads the URL configured for the named remote.
	RemoteURL(ctx context.Context, root, remote string) (string, error)
	// ResolveRefOID resolves a ref to its current commit ID.
	ResolveRefOID(ctx context.Context, root, ref string) (string, error)
	// CommitCountBetween counts commits reachable from head but not base using full commit OIDs.
	CommitCountBetween(ctx context.Context, root, baseOID, headOID string) (int, error)
	// IsAncestor reports whether ancestorOID is reachable from descendantOID in local history.
	IsAncestor(ctx context.Context, root, ancestorOID, descendantOID string) (bool, error)
	// Stage adds the selected paths, or all changes, to the index.
	Stage(ctx context.Context, root string, paths []string, all bool) error
	// Unstage removes the selected changes from the index without changing working files.
	Unstage(ctx context.Context, root string, paths []string, all bool) error
	// DiscardTracked restores selected tracked working files from the index.
	DiscardTracked(ctx context.Context, root string, paths []string, all bool) error
	// DeleteUntracked removes only confirmed untracked leaf paths.
	DeleteUntracked(ctx context.Context, root string, paths []string) ([]string, error)
	// Commit records the staged index with the provided message.
	Commit(ctx context.Context, root, message string) (oid, shortOID string, err error)
	// Push sends HEAD to the explicit destination, applying tracking or a lease as requested.
	Push(ctx context.Context, params PushParams) (gitops.PushResult, error)
	// Fetch refreshes remote refs without integrating them into HEAD.
	Fetch(ctx context.Context, root string, remote mo.Option[string]) (gitops.FetchResult, error)
	// PullFFOnly updates the current branch only if no merge or rebase is needed.
	PullFFOnly(ctx context.Context, root string) (gitops.PullResult, error)
	// CheckoutBranch creates or switches to a branch without discarding changes.
	CheckoutBranch(ctx context.Context, root, branch string, create bool) (gitops.CheckoutResult, error)
	// StagedDiffForDraft returns bounded input and a verified hash for the expected staged snapshot.
	StagedDiffForDraft(
		ctx context.Context,
		root, expectedIndexHash string,
		maxBytes int,
	) (diffText string, indexHash string, truncated bool, err error)
	// ReviewDiffForDraft returns bounded committed input for the selected pair, rejecting an empty range.
	ReviewDiffForDraft(
		ctx context.Context,
		root, sourceRef, targetRef string,
		maxBytes int,
	) (diffText string, truncated bool, err error)
}

// ReviewInspectRequest selects a hosted repository and branch pair for lookup.
type ReviewInspectRequest struct {
	RemoteURL    string            // Configured URL identifying the hosted repository.
	SourceBranch string            // Source branch to match.
	TargetBranch string            // Target branch to match.
	SourceTipOID mo.Option[string] // Local source tip used to prefer an exact merged head match.
}

// ReviewCreateRequest supplies the hosted target and user-approved content.
type ReviewCreateRequest struct {
	RemoteURL    string // Configured URL identifying the hosted repository.
	SourceBranch string // Branch that supplies the changes.
	TargetBranch string // Branch the changes would merge into.
	Title        string // User-approved review title.
	Description  string // User-approved review body.
	Draft        bool   // Create a draft review rather than marking it ready.
}

// HostedReviewer looks up and submits reviews independently of local Git writes.
type HostedReviewer interface {
	// InspectReview checks CLI readiness and searches for an open or merged review candidate of the pair.
	InspectReview(ctx context.Context, req ReviewInspectRequest) (gitops.ReviewStatus, error)
	// CreateReview submits the explicitly approved review.
	CreateReview(ctx context.Context, req ReviewCreateRequest) (gitops.CreateReviewResult, error)
}

// GenerateTextRequest supplies an isolated one-shot generation prompt and backend preferences.
type GenerateTextRequest struct {
	Backend      config.Backend    // Configured backend to invoke.
	Model        mo.Option[string] // Explicit model override.
	Thinking     mo.Option[string] // Explicit effort override.
	SystemPrompt string            // System instructions governing the response.
	Prompt       string            // Bounded input to the generator.
}

// TextGenerator produces text without a persistent coding session.
type TextGenerator interface {
	// GenerateText runs one isolated generation and honors cancellation.
	GenerateText(ctx context.Context, req GenerateTextRequest) (string, error)
}

// TextGeneratorRegistration pairs a driver kind with its isolated text generator in priority order.
type TextGeneratorRegistration struct {
	Driver    driver.Kind   // Configured driver kind handled by Generator.
	Generator TextGenerator // Isolated one-shot text generator for Driver.
}

// SettingsReader supplies effective drafting preferences.
type SettingsReader interface {
	// Resolve reads the namespace with optional project inheritance.
	Resolve(
		ctx context.Context,
		ns settings.Namespace,
		projectKey mo.Option[string],
	) (settings.ResolvedNamespace, error)
}

// CatalogBackend combines a configured backend with its live availability.
type CatalogBackend struct {
	Name       string            // Name used in writing preferences.
	Config     config.Backend    // Configuration used to invoke the backend.
	Available  bool              // The configured backend is currently available.
	Diagnostic mo.Option[string] // Reason the backend is unavailable, when known.
}

// CatalogReader supplies configured backend candidates and availability.
type CatalogReader interface {
	// Backends lists configured backends with current availability checks.
	Backends(ctx context.Context) []CatalogBackend
}

// LiveNotifier tells the Workbench that checkout state should be refreshed.
type LiveNotifier interface {
	// NotifyGitChanged invalidates observations for an authorized physical checkout.
	NotifyGitChanged(root string)
}

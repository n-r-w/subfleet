package web

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

//go:generate go tool mockgen -source=checkout_interfaces.go -destination=checkout_interfaces_mock_test.go -package=web -build_constraint=!integration

// ReviewUsecase resolves the selected checkout before reading workspace data.
type ReviewUsecase interface {
	// Mentions finds paths relative to a verified directory.
	Mentions(context.Context, ReviewTarget, string) (Mentions, error)
	// Checkouts lists navigation rows independently of comparison reads.
	Checkouts(context.Context, string) (TaskCheckouts, error)
	// Changes combines local status and optional Git history for the selected checkout.
	Changes(
		ctx context.Context,
		target ReviewTarget,
		base, commit mo.Option[string],
	) (Changes, error)
	// Diff reads layer-exact bounded sections without treating the expected root as authority.
	Diff(
		ctx context.Context,
		target ReviewTarget,
		root, path string,
		layer gitops.DiffLayer,
		base, commit mo.Option[string],
	) (ReviewDiff, error)
	// SaveDiffFile verifies the checkout and atomically replaces an existing regular working-tree file.
	SaveDiffFile(ctx context.Context, cmd SaveDiffFileCommand) (SavedDiffFile, error)
}

// GitOpsUsecase operates on a selected Workbench checkout.
type GitOpsUsecase interface {
	// Stage adds selected changes to the index.
	Stage(ctx context.Context, cmd GitPathSelectionCommand) error
	// Unstage removes selected changes from the index without modifying working files.
	Unstage(ctx context.Context, cmd GitPathSelectionCommand) error
	// Discard restores selected tracked unstaged paths.
	Discard(ctx context.Context, cmd GitPathSelectionCommand) error
	// DeleteUntracked deletes only the confirmed untracked leaf paths.
	DeleteUntracked(ctx context.Context, cmd GitDeleteUntrackedCommand) (gitops.DeleteUntrackedResult, error)
	// Commit records staged changes and optionally pushes after committing.
	Commit(ctx context.Context, cmd GitCommitCommand) (gitops.CommitResult, error)
	// Push sends HEAD to the reviewed destination.
	Push(ctx context.Context, cmd GitPushCommand) (gitops.PushResult, error)
	// Fetch updates remote refs without integrating changes.
	Fetch(ctx context.Context, cmd GitFetchCommand) (gitops.FetchResult, error)
	// Pull integrates upstream changes only by fast-forward.
	Pull(ctx context.Context, cmd GitPullCommand) (gitops.PullResult, error)
	// Checkout selects a local branch without discarding changes.
	Checkout(ctx context.Context, cmd GitCheckoutCommand) (gitops.CheckoutResult, error)
	// ReviewStatus reports readiness and existing reviews for a branch pair.
	ReviewStatus(ctx context.Context, cmd GitReviewQuery) (gitops.ReviewStatus, error)
	// CreateReview submits user-approved review content.
	CreateReview(ctx context.Context, cmd GitCreateReviewCommand) (gitops.CreateReviewResult, error)
	// WritingBackends lists configured backends that support isolated drafting.
	WritingBackends(ctx context.Context) ([]gitops.WritingBackend, error)
	// DraftCommit generates text from the reviewed staged snapshot.
	DraftCommit(ctx context.Context, cmd GitDraftCommitCommand) (gitops.DraftCommitResult, error)
	// DraftReview generates text from the committed changes of the selected pair.
	DraftReview(ctx context.Context, cmd GitDraftReviewCommand) (gitops.DraftReviewResult, error)
}

// FileBrowserUsecase lists host and project paths for the Workbench.
type FileBrowserUsecase interface {
	FileDecorationsUsecase
	// FileTree lists one directory in the verified checkout.
	FileTree(
		ctx context.Context,
		target FileBrowserTarget,
		path string,
		includeIgnored, membershipOnly bool,
	) (ProjectTreeResult, error)
	// SearchFiles ranks matches inside the verified checkout.
	SearchFiles(
		ctx context.Context,
		target FileBrowserTarget,
		query string,
		includeIgnored, membershipOnly bool,
	) (ProjectSearchResult, error)
	// ListHostEntries lists an independent host directory.
	ListHostEntries(
		ctx context.Context,
		path string,
		showHidden, dirsOnly bool,
		prefix mo.Option[string],
	) (HostEntriesResult, error)
}

// FileAvailability classifies candidate file grant tokens.
type FileAvailability struct {
	// Available holds valid grants currently resolving to regular files.
	Available []string
	// Expired holds unknown, expired, or evicted grant tokens eligible for renewal.
	Expired []string
}

// FileUsecase issues browser grants and serves files authorized by transcript or browser grants.
type FileUsecase interface {
	// OpenBrowserFile admits a selected browser path and issues a grant.
	OpenBrowserFile(ctx context.Context, req OpenBrowserFileRequest) (FileInspectView, error)
	// AvailableFiles classifies candidate tokens into available files and expired grants.
	AvailableFiles(ctx context.Context, tokens []string) FileAvailability
	// InspectFile reads metadata and a bounded preview for a grant.
	InspectFile(ctx context.Context, token string) (FileInspectView, error)
	// SaveFile conditionally and atomically saves UTF-8 text through an active grant.
	SaveFile(ctx context.Context, cmd SaveFileCommand) (FileInspectView, error)
	// CheckFileBlameStatus checks Git eligibility for a granted source file.
	CheckFileBlameStatus(ctx context.Context, token string) (FileBlameStatusView, error)
	// BlameFile attributes the current source rows of a granted file.
	BlameFile(ctx context.Context, token string) (FileBlameView, error)
	// OpenFile opens the host file authorized by a grant.
	OpenFile(ctx context.Context, token string) (OpenedFile, error)
	// OpenHTMLPreview returns the validated source for a sandboxed HTML response.
	OpenHTMLPreview(ctx context.Context, token string) (HTMLPreview, error)
}

// Package workbench coordinates reviewed host choices and managed commands.
package workbench

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	checkout "github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=workbench -build_constraint=!integration . Catalog,Execution,Directories,Inspection,Workspaces,ReviewFiles,GitInspector,WorkspaceCheckouts,CheckoutFileSaver

// ErrInvalidDirectory identifies a host path that the operator can correct.
var ErrInvalidDirectory = errors.New("invalid directory")

// ErrUnknownOrchestrator identifies a managed orchestrator configuration absent from the active publication.
var ErrUnknownOrchestrator = errors.New("unknown orchestrator")

// InvalidError reports an invalid or unsupported request parameter that maps to HTTP 400.
type InvalidError struct {
	// Cause is the underlying validation or capability error.
	Cause error
	// Field names the offending request field when applicable.
	Field string
}

// Error returns the underlying validation error message.
func (e InvalidError) Error() string { return e.Cause.Error() }

// Unwrap exposes the underlying validation error.
func (e InvalidError) Unwrap() error { return e.Cause }

// UpstreamError reports an upstream driver probe or live refresh failure that maps to HTTP 502.
type UpstreamError struct {
	// Cause is the sanitized upstream failure returned by the assistant driver.
	Cause error
}

// Error returns the underlying upstream error message.
func (e UpstreamError) Error() string { return e.Cause.Error() }

// Unwrap exposes the underlying upstream error.
func (e UpstreamError) Unwrap() error { return e.Cause }

// DirectoryEntry describes a child folder and its direct Git marker.
type DirectoryEntry struct {
	Name, Path string // Child directory basename and absolute host path.
	IsGit      bool   // Reports whether the directory contains a direct Git marker.
}

// DirectoryListing contains one level of host navigation.
type DirectoryListing struct {
	Path, HomePath string            // Listed canonical directory path and user home directory.
	ParentPath     mo.Option[string] // Parent directory path, absent at the filesystem root.
	IsRoot         bool              // Reports whether Path is the filesystem root.
	Entries        []DirectoryEntry  // Direct child directories visible in this listing.
}

// WorkflowOption pairs a permitted workflow identifier with its human-readable description.
type WorkflowOption struct {
	// ID is the stable workflow identifier.
	ID string
	// Description is the human-readable workflow summary.
	Description string
}

// LaunchOptions lists names and workflow choices from one publication.
type LaunchOptions struct {
	Names, Workflows []string         // Permitted configuration names and workflow identifiers.
	WorkflowOptions  []WorkflowOption // Permitted workflows with human-readable descriptions.
	Revision         string           // Publication revision pinning the returned choices.
}

// LaunchOrchestrator describes one managed orchestrator's cached catalog, defaults, and refresh capability.
type LaunchOrchestrator struct {
	// Name is the named managed orchestrator configuration key.
	Name string
	// Catalog holds the cached model inventory and image support metadata.
	Catalog chat.CatalogSnapshot
	// DefaultSelection is the pre-selected launch choice after precedence resolution.
	DefaultSelection mo.Option[chat.Selection]
	// ConfiguredSelection is the immutable static configuration baseline, if any.
	ConfiguredSelection mo.Option[chat.Selection]
	// CanRefreshModels reports whether pre-session catalog refresh is supported.
	CanRefreshModels bool
	// CatalogUpdatedAt records when Catalog was last observed.
	CatalogUpdatedAt mo.Option[time.Time]
}

// LaunchCatalog captures one atomic publication of workflows and persisted orchestrator launch state.
type LaunchCatalog struct {
	// Revision pins the publication revision for staleness checks.
	Revision string
	// Workflows lists permitted workflow identifiers.
	Workflows []string
	// WorkflowOptions lists permitted workflows with human-readable descriptions.
	WorkflowOptions []WorkflowOption
	// Orchestrators lists configured managed orchestrators sorted by configuration name.
	Orchestrators []LaunchOrchestrator
}
type (

	// Catalog reads the current root selection policy.
	Catalog interface{ LaunchOptions() LaunchOptions }

	// Directories resolves host paths, treating Git as optional metadata.
	Directories interface {
		ListDirectories(context.Context, string, bool) (DirectoryListing, error)
		// FilterExistingDirectories returns live directory paths in input order without duplicates.
		FilterExistingDirectories(ctx context.Context, paths []string) []string
		ResolveWorkingDirectory(string) (string, error)
		ResolveGitCommonDir(context.Context, string) (mo.Option[string], error)
	}
)

// Inspection reads workspace origins and operation receipts.
type Inspection interface {
	KnownDirectories(context.Context) ([]string, error)
	// ReadImage loads the original bytes and recorded MIME type of a conversation part.
	ReadImage(context.Context, string, string) (chat.ImageBlob, error)
	ReadReceipt(context.Context, string) (chat.Intent, chat.Receipt, error)
}

// TaskRepoAnchor pins the live repository used for sibling discovery.
type TaskRepoAnchor struct {
	Root         string // Verified working tree for Git inventory.
	GitCommonDir string // Physical repository identity.
	AllowMain    bool   // Main is an alternate to a linked chat checkout.
}

// ReviewOrigin never substitutes an inferred grouping hint for a physical directory.
type ReviewOrigin struct {
	GitCommonDir    mo.Option[string] // Repository identity recorded at launch for removed directories.
	SessionID       mo.Option[string] // Session identifier owning this workspace, none for the task root.
	PhysicalCWD     string            // Canonical physical working directory of the session or task.
	InitialGitError mo.Option[string] // Git discovery error recorded at task creation, if any.
}

// MentionEntry separates target identity from the path used to expand a directory.
type MentionEntry struct {
	AbsPath string            // Absolute reference path.
	NavPath mo.Option[string] // Composer navigation prefix for a directory.
	Name    string            // Displayed basename.
	Parent  string            // Display parent context, if any.
	IsDir   bool              // Whether the target is a directory.
}

// MentionResult contains bounded suggestions from a verified directory.
type MentionResult struct {
	Entries   []MentionEntry // Matching entries.
	Truncated bool           // Results may be incomplete because of the scan budget or result cap.
}

// ReviewFiles reads the host checkout without using project identity as a path.
type ReviewFiles interface {
	Search(ctx context.Context, cwd, query string, limit int) (MentionResult, error)
	Status(ctx context.Context, root string) (checkout.Status, error)
	// Diff reads layer-exact bounded local comparison sections from one admitted status snapshot.
	Diff(ctx context.Context, root, path string, selection checkout.LayerSelection) (checkout.Diff, error)
}

// SavedFile reports the verified hash and byte size written by an atomic checkout save.
type SavedFile struct {
	// ContentHash is the lowercase hex SHA-256 of the exact bytes written to disk.
	ContentHash string
	// Size is the exact byte length written to disk.
	Size int64
}

// CheckoutFileSaver performs conditional atomic saves inside a verified checkout root.
type CheckoutFileSaver interface {
	// SaveCheckoutFile validates and atomically replaces an existing regular file under root.
	SaveCheckoutFile(
		ctx context.Context,
		root, relPath string,
		content []byte,
		expectedHash string,
	) (SavedFile, error)
}

// GitInspector reads the Git state and historical changes of a verified checkout.
type GitInspector interface {
	// InspectState resolves the comparison base and observes the current branch and index.
	InspectState(
		ctx context.Context,
		root string,
		requestedBase, worktreeBase mo.Option[string],
	) (gitops.CheckoutState, error)
	// CommittedChanges lists changes between the merge base and HEAD.
	CommittedChanges(ctx context.Context, root, baseRef string) (gitops.CommittedChanges, error)
	// RecentCommits returns up to limit recent commits reachable from HEAD.
	RecentCommits(ctx context.Context, root string, limit int) ([]gitops.CommitSummary, error)
	// CommitDetail returns commit metadata and the paths changed by the commit.
	CommitDetail(ctx context.Context, root, commit string) (gitops.CommitDetail, error)
	// CommittedDiff returns metadata and the bounded comparison section for one base-compared file.
	CommittedDiff(
		ctx context.Context,
		root, baseRef, path string,
	) (gitops.CommittedFile, checkout.ComparisonSection, error)
	// CommitFileDiff returns metadata and the bounded comparison section for one file in a commit.
	CommitFileDiff(
		ctx context.Context,
		root, commit, path string,
	) (gitops.CommittedFile, checkout.ComparisonSection, error)
}

// ReviewRoot supplies a physical root and any required project registration.
type ReviewRoot struct {
	Checkout   mo.Option[workspace.CheckoutInfo] // Live identity for verified path selections.
	Path       string                            // Physical Git top level.
	ProjectKey mo.Option[string]                 // Registered owner or live checkout binding.
	BaseRef    mo.Option[string]                 // Registered project comparison base.
}

// LiveWorktree supplies a verified alternate checkout for task navigation.
type LiveWorktree struct {
	PhysicalPath string                 // Canonical checkout root.
	Info         workspace.CheckoutInfo // Observed Git facts.
}

// RootObservation preserves launch evidence independently of repository fallback.
type RootObservation struct {
	Root       string                 // Discovered top level, if available.
	Info       workspace.CheckoutInfo // Git identity at the discovered root.
	Err        error                  // Directory discovery or containment failure.
	InspectErr error                  // Git metadata failure after discovery.
}

// WorkspaceCheckouts selects live review roots and observes their Git identity.
type WorkspaceCheckouts interface {
	// ResolveTaskAnchor selects a verified repository from the ordered task origins.
	ResolveTaskAnchor(context.Context, []ReviewOrigin) (TaskRepoAnchor, RootObservation, error)
	// ListTaskLiveWorktrees returns ordered siblings excluding the observed launch root.
	ListTaskLiveWorktrees(context.Context, TaskRepoAnchor, mo.Option[string]) ([]LiveWorktree, error)
	// CheckoutGuarded reports lifecycle exclusions on a member checkout.
	CheckoutGuarded(context.Context, string) (bool, error)
	// TaskMentionDirectory verifies the registered task directory for task-only mentions.
	TaskMentionDirectory(ctx context.Context, task string) (string, error)
	// SelectReviewOrigins returns ordered alternatives and the exact selected index.
	SelectReviewOrigins(ctx context.Context, task string, session mo.Option[string]) ([]ReviewOrigin, int, error)
	// ReviewWorktree discovers the top level for one authorized origin.
	ReviewWorktree(ctx context.Context, cwd string) (string, error)
	// InspectReviewCheckout confirms live Git identity at a discovered root.
	InspectReviewCheckout(ctx context.Context, root string) (workspace.CheckoutInfo, error)
	// ResolveReviewRoot discovers the selected root and checks an optional precondition.
	ResolveReviewRoot(ctx context.Context, selection ReviewSelection, expected mo.Option[string]) (ReviewRoot, error)
	// VerifyDiffRoot requires live authorization before writing a working file.
	VerifyDiffRoot(ctx context.Context, selection ReviewSelection, expected string) error
	// ResolveCheckoutBinding identifies the containing project and matching worktree base.
	ResolveCheckoutBinding(
		ctx context.Context,
		checkout workspace.CheckoutInfo,
	) (projectKey mo.Option[string], worktreeBaseRef mo.Option[string], err error)
}

// Workspaces provides registry and checkout checks for directory browsing and managed launches.
type Workspaces interface {
	LaunchProject(context.Context, string) (workspace.Project, error)
	ValidateWorktreeForLaunch(context.Context, string, string, string) (workspace.Worktree, error)
	WorktreeRemovedForTask(context.Context, string) (bool, error)
	ExplicitProjectKeys(context.Context) (map[string]struct{}, error)
}

// Create pins the reviewed host workspace for admission.
type Create struct {
	// Project identifies the canonical project to register with the launch.
	Project workspace.Project
	// WorktreeID is the checkout binding selected for the managed chat.
	WorktreeID                        mo.Option[string]
	Origin                            delegation.Origin         // Verified host origin and Git common directory.
	Configuration, Revision, Workflow string                    // Launch config, revision, and workflow.
	LaunchOverride                    mo.Option[chat.Selection] // Optional explicit launch model and thinking override.
}

// Fleet owns preview, confirmation and independent cancellation.
type Fleet interface {
	Preview(context.Context, branch.Target) (branch.Scope, error)
	Stop(context.Context, chat.Intent, branch.Scope) (chat.Receipt, branch.Scope, error)
}

// Execution owns durable admission and handle lifetimes.
type Execution interface {
	CreateChat(context.Context, chat.Intent, Create) (chat.Receipt, error)
	CommandChat(context.Context, chat.Intent, chat.Request) (chat.Receipt, error)
	// LaunchCatalog returns the active publication's workflows and persisted orchestrator catalogs,
	// scheduling non-blocking background probes for stale or missing refreshable orchestrators.
	LaunchCatalog(context.Context) (LaunchCatalog, error)
	// RefreshOrchestrator probes one orchestrator's model catalog against a revision-fenced publication.
	RefreshOrchestrator(context.Context, string, string) (LaunchOrchestrator, error)
	// RefreshChatModels refreshes one managed chat's model catalog and returns its updated state and refresh support.
	RefreshChatModels(context.Context, string) (chat.State, bool, error)
}

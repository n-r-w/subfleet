// Package workbench coordinates reviewed host choices and managed commands.
package workbench

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	checkout "github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=workbench -build_constraint=!integration . Directories,Inspection,Workspaces,TaskDirectoryVerifier,ReviewOrigins,ReviewFiles,RootCheckoutReader,GitInspector,WorkspaceCheckouts,CheckoutFileSaver

// ErrInvalidDirectory identifies a host path that the operator can correct.
var ErrInvalidDirectory = errors.New("invalid directory")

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

// LaunchOptions lists names and workflow IDs from one publication.
type LaunchOptions struct {
	Names, Workflows []string // Permitted configuration names and workflow identifiers.
	Revision         string   // Publication revision pinning the returned choices.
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

// ReviewOrigin never substitutes an inferred grouping hint for a physical directory.
type ReviewOrigin struct {
	GitCommonDir    mo.Option[string] // Repository identity recorded at launch for removed directories.
	SessionID       mo.Option[string] // Session identifier owning this workspace, none for the task root.
	PhysicalCWD     string            // Canonical physical working directory of the session or task.
	InitialGitError mo.Option[string] // Git discovery error recorded at task creation, if any.
}

// ReviewOrigins returns the task root and its entire verified delegation tree.
type ReviewOrigins interface {
	ReviewDirectories(context.Context, string) ([]ReviewOrigin, error)
}

// RootCheckoutReader supplies live checkout labels without inspecting changed files.
type RootCheckoutReader interface {
	InspectCheckout(context.Context, string) (workspace.CheckoutInfo, error)
}

// TaskDirectoryVerifier verifies a task's registered directory for task-only mentions.
type TaskDirectoryVerifier interface {
	ResolveTaskDirectory(ctx context.Context, taskID string) (string, error)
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
	Worktree(ctx context.Context, cwd string) (string, error)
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

// ProjectCheckout identifies a verified directory and its optional Git binding.
type ProjectCheckout struct {
	// ProjectKey identifies the registered project.
	ProjectKey string
	// PhysicalCWD is the canonical checkout directory.
	PhysicalCWD string
	// GitCommonDir is the registered repository identity, absent for plain folders.
	GitCommonDir mo.Option[string]
	// BaseRef is the recorded comparison base, when available.
	BaseRef mo.Option[string]
}

// WorkspaceCheckouts verifies registered project checkouts and reads live checkout bindings.
type WorkspaceCheckouts interface {
	// ResolveProjectCheckout verifies a selected registered project checkout.
	ResolveProjectCheckout(
		ctx context.Context,
		projectKey string,
		worktreeID mo.Option[string],
	) (ProjectCheckout, error)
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
	Origin                            delegation.Origin // Verified host origin and Git common directory.
	Configuration, Revision, Workflow string            // Launch config, revision, and workflow.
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
}

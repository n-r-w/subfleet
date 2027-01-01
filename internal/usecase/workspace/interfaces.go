package workspace

import (
	"context"
	"errors"
	"io"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// MemoryProjectSync updates the derived index after a project policy commit.
type MemoryProjectSync interface {
	PurgeProject(ctx context.Context, projectKey string)
	EnqueueProject(ctx context.Context, projectKey string) bool
}

//go:generate go tool mockgen -source=interfaces.go -exclude_interfaces=Repository -destination=interfaces_mock_test.go -package=workspace -build_constraint=!integration
//go:generate go tool mockgen -destination=repository_mock_test.go -package=workspace -build_constraint=!integration . Repository
//go:generate go tool mockgen -source=git.go -destination=git_mock_test.go -package=workspace -build_constraint=!integration

// TerminalReleaser drains shells when a checkout is removed or loses its last owner.
type TerminalReleaser interface {
	// CloseDirectoryTree waits for launches and shells rooted in the checkout to stop.
	CloseDirectoryTree(ctx context.Context, rootDir string) error
	// CloseDirectories closes exact directory pools after the ownership transaction commits.
	CloseDirectories(ctx context.Context, cwds []string)
}

// Repository persists project and worktree changes and serializes removal admission.
type Repository interface {
	ListProjects(context.Context) ([]workspace.Project, error)
	GetProject(context.Context, string) (workspace.Project, error)
	// GetProjectWithGroups reads one project and its sorted group IDs in one read transaction.
	GetProjectWithGroups(context.Context, string) (workspace.Project, []string, error)
	// ValidateProjectGroupIDs verifies that every supplied group ID exists in the catalog.
	ValidateProjectGroupIDs(context.Context, []string) error
	// UpsertExplicitProject registers a project and optionally assigns durable group memberships in one transaction.
	UpsertExplicitProject(context.Context, workspace.Project, []string, bool) (workspace.Project, []string, error)
	FindProjectOrigin(context.Context, string) (NavigationOrigin, error)
	FindHistoricalProjectOrigin(context.Context, string) (NavigationOrigin, error)
	// UpdateProjectGeneral atomically updates display_name, group memberships, or both.
	UpdateProjectGeneral(
		context.Context,
		workspace.Project,
		mo.Option[string],
		mo.Option[[]string],
	) (workspace.Project, []string, error)
	// UpdateSetupScript persists the project's setup script and returns snapshot-consistent group IDs.
	UpdateSetupScript(context.Context, workspace.Project, mo.Option[string]) (workspace.Project, []string, error)
	UpdateMemoryExclusion(context.Context, workspace.Project, bool) (workspace.Project, error)
	ListNavigationOriginsForBackfill(context.Context) ([]NavigationOrigin, error)
	BackfillProjects(context.Context, []BackfillProject) error
	ListProjectWorktrees(context.Context, string) ([]workspace.Worktree, error)
	ListAllReadyWorktrees(context.Context) ([]workspace.Worktree, error)
	GetWorktree(context.Context, string) (workspace.Worktree, error)
	ListCreatingWorktrees(context.Context) ([]workspace.Worktree, error)
	ListActiveWorktreePaths(context.Context) ([]string, error)
	InsertCreatingWorktree(context.Context, workspace.Project, workspace.Worktree) error
	UpdateCreatingBranchIntent(context.Context, string, string, string) error
	MarkWorktreeReady(context.Context, string, string) (workspace.Worktree, error)
	SetWorktreeCleanupDiagnostic(context.Context, string, string) error
	DeleteCreatingWorktree(context.Context, string) error
	InsertExternalWorktree(context.Context, workspace.Project, workspace.Worktree) error
	// DeleteExternalWorktree forgets the row and reports affected tasks and any orphaned path.
	DeleteExternalWorktree(
		context.Context,
		string,
		string,
	) (affected []string, orphanedPath mo.Option[string], err error)
	ListProjectChats(context.Context, string) ([]ProjectChat, error)
	AdmitWorktreeRemoval(context.Context, string, string) (RemovalAdmission, error)
	ReleaseWorktreeRemovalGuard(context.Context, string) error
	AdmitCheckoutDrain(context.Context, string, string) (CheckoutDrain, error)
	VerifyCheckoutIdle(context.Context, string, string) error
	FinalizeWorktreeRemoval(context.Context, string, string) ([]string, error)
	TaskCheckout(context.Context, string) (TaskCheckout, error)
}

// ErrProjectCleanup identifies a failed attempt to remove an unfinished project directory.
var ErrProjectCleanup = errors.New("failed to remove partial project")

// DirResolver prepares and observes host directories under the host path policy.
type DirResolver interface {
	ResolveWorkingDirectory(string) (string, error)
	ResolveGitCommonDir(context.Context, string) (mo.Option[string], error)
	// CreateProjectDirectory prepares a private sibling, removing it on failure.
	// Success publishes it at the final path without replacing any existing entry.
	CreateProjectDirectory(context.Context, string, func(string) error) error
	EnsurePrivateDirectory(string) error
	PathExistsNoFollow(string) (bool, error)
}

// OperationOutputs stores temporary logs for validated operation IDs.
type OperationOutputs interface {
	Create(string) (OperationOutputWriter, error)
	Open(string) (io.ReadCloser, error)
	Remove(string) error
	Sweep() error
}

// OperationOutputWriter records a complete stream and summarizes bytes written.
type OperationOutputWriter interface {
	io.WriteCloser
	Summary() OperationOutput
}

// OperationOutput summarizes the full output stored on disk.
type OperationOutput struct {
	// OutputBytes counts bytes written to the output file.
	OutputBytes int64
	// OutputPreview contains a bounded prefix of the output.
	OutputPreview string
}

// CatalogConfig supplies the active default prefix for new branches.
type CatalogConfig interface {
	WorktreeBranchPrefix() string
}

// ExecutionReleaser closes idle handles already admitted for checkout teardown.
type ExecutionReleaser interface {
	ReleaseCheckout(context.Context, CheckoutDrain) error
}

// LiveNotifier invalidates views after committed workspace mutations.
type LiveNotifier interface {
	NotifyWorkspaceChanged()
	NotifyTasksChanged([]string)
	// NotifyOwnerRemoved publishes the committed removal of a checkout identity.
	NotifyOwnerRemoved(web.MonitorRemoved)
}

// NavigationOrigin describes a persisted navigation root's project evidence.
type NavigationOrigin struct {
	// GitCommonDir is the shared Git metadata path, blank for plain directories.
	GitCommonDir string
	// PhysicalCWD is the observed physical directory.
	PhysicalCWD string
	// Managed reports whether the origin was explicitly managed by Subfleet.
	Managed bool
	// InitializedAtMs is the root's creation timestamp.
	InitializedAtMs int64
}

// ProjectChat supplies the inputs to checkout association and project counts.
type ProjectChat struct {
	// ID is the navigation root identifier.
	ID string
	// ProjectKey identifies the navigation origin's project.
	ProjectKey string
	// PhysicalCWD is the root's canonical working directory.
	PhysicalCWD string
	// WorktreeID is the durable association when one was recorded.
	WorktreeID mo.Option[string]
	// Archived reports whether the chat is archived.
	Archived bool
	// Running reports active managed work.
	Running bool
}

// CheckoutDrain names the idle handles associated with a guarded checkout.
type CheckoutDrain struct {
	// TaskIDs identifies idle managed roots that may have an open handle.
	TaskIDs []string
	// Sessions identifies delegated sessions retaining inactive resources.
	Sessions []CheckoutSession
}

// CheckoutSession identifies a delegated handle using its stable and owner-local identities.
type CheckoutSession struct {
	// ID is the global session identifier.
	ID string
	// Owner is the orchestrator owning the session.
	Owner string
	// LocalID is the session's ID within its owner.
	LocalID string
}

// RemovalAdmission is the reversible, writer-guarded removal snapshot.
type RemovalAdmission struct {
	// Project is the owning project.
	Project workspace.Project
	// Worktree is the guarded checkout.
	Worktree workspace.Worktree
	// NeedsDrain reports whether any idle handles may still need closing.
	NeedsDrain bool
}

// TaskCheckout identifies a task's original checkout and durable removal state.
type TaskCheckout struct {
	// PhysicalCWD is the original working directory.
	PhysicalCWD string
	// WorktreeID identifies the bound worktree, if one is still registered.
	WorktreeID mo.Option[string]
	// ProjectKey identifies the bound worktree's project.
	ProjectKey string
	// Removed is the durable removal marker, independent of path reuse.
	Removed bool
}

// LiveWorktree combines inventory metadata with a verified checkout.
type LiveWorktree struct {
	PhysicalPath string                        // Canonical working tree.
	Entry        workspace.LinkedWorktreeEntry // Inventory including lock state.
	Info         workspace.CheckoutInfo        // Live repository identity.
}

// LiveWorktrees admits live checkout selections independently of registry membership.
type LiveWorktrees interface {
	// ListProjectLiveWorktrees reads eligible linked checkouts of a registered project.
	ListProjectLiveWorktrees(context.Context, string) ([]LiveWorktree, error)
	// VerifyProjectWorktreePath checks a direct path and effective top level.
	VerifyProjectWorktreePath(context.Context, string, string) (LiveWorktree, error)
	// VerifyImportCandidate admits a named branch from the resolved repository.
	VerifyImportCandidate(context.Context, string, string, string) (LiveWorktree, error)
}

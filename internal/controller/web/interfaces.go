// Package web serves the embedded Web Monitor SPA, Web REST API, and unified SSE stream.
package web

import (
	"context"
	"errors"
	"io"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// WorkStageUsecase manages the catalog and active task assignments.
type WorkStageUsecase interface {
	ListWorkStages(context.Context) ([]WorkStageSummary, error)
	CreateWorkStage(context.Context, CreateWorkStageRequest) (WorkStageSummary, error)
	UpdateWorkStage(context.Context, UpdateWorkStageRequest) (WorkStageSummary, error)
	ReorderWorkStages(context.Context, ReorderWorkStagesRequest) ([]WorkStageSummary, error)
	DeleteWorkStage(context.Context, string) (DeleteWorkStageResult, error)
	SetTaskWorkStage(context.Context, string, mo.Option[string]) (SetTaskWorkStageResult, error)
}

// ProjectUsecase exposes the workspace registry, Git refs, and managed checkout operations.
type ProjectUsecase interface {
	UpdateProjectMemory(context.Context, string, bool) (ProjectMemoryReceipt, error)
	ListProjects(context.Context) ([]ProjectSummary, error)
	InspectPath(context.Context, string) (ProjectSummary, error)
	// AddProject registers a path with an optional user-facing label.
	AddProject(context.Context, string, string) (ProjectSummary, error)
	GetProject(context.Context, string) (ProjectSummary, error)
	// UpdateProjectName changes only the label shown to the user.
	UpdateProjectName(context.Context, string, string) (ProjectSummary, error)
	UpdateSetupScript(context.Context, string, string) (ProjectSummary, error)
	ProjectRefs(context.Context, string) (ProjectRefs, error)
	PathRefs(context.Context, string) (ProjectRefs, error)
	FetchProjectRefs(context.Context, string, mo.Option[string]) (ProjectRefs, error)
	FetchPathRefs(context.Context, string, mo.Option[string]) (ProjectRefs, error)
	ListAllWorktrees(context.Context) ([]WorktreeView, error)
	ListProjectWorktrees(context.Context, string, bool) (ProjectWorktrees, error)
	StartProject(context.Context, CreateProjectRequest) (ProvisionOperation, error)
	StartProvision(context.Context, ProvisionRequest) (ProvisionOperation, error)
	GetOperation(context.Context, string) (ProvisionOperation, error)
	OpenOperationOutput(string) (io.ReadCloser, error)
	CancelOperation(context.Context, string) (ProvisionOperation, error)
	DiscoverExternalWorktrees(context.Context, string) ([]workspace.LinkedWorktreeEntry, error)
	ImportExternalWorktree(context.Context, string, string) (WorktreeView, error)
	ForgetExternalWorktree(context.Context, string, string) error
	RemoveManagedWorktree(context.Context, RemoveRequest) (RemoveResult, error)
}

// ProjectRefs is the observed branch inventory and checkout occupancy.
type ProjectRefs struct {
	// Remote lists remote-tracking branches.
	Remote []workspace.GitRef
	// Local lists local branches.
	Local []workspace.GitRef
	// Default is the ref selected by default for a new checkout.
	Default mo.Option[string]
	// DefaultBranch is the protected short branch name, if known.
	DefaultBranch mo.Option[string]
	// HasRemote reports whether a remote can be refreshed.
	HasRemote bool
	// MainBranch is the branch currently checked out at the project root.
	MainBranch mo.Option[string]
	// Occupancy matches local branch names to existing checkouts.
	Occupancy map[string]workspace.BranchOccupancy
}

// ProjectSummary carries project metadata and current navigation counts.
type ProjectSummary struct {
	// Project is the canonical registration or inspected project.
	Project workspace.Project
	// Registered reports whether the project exists in the registry.
	Registered bool
	// ActiveChats counts visible non-archived roots.
	ActiveChats int
	// ArchivedChats counts archived roots.
	ArchivedChats int
	// ReadyWorktrees counts live ready linked checkouts.
	ReadyWorktrees int
}

// CreateProjectRequest creates a new child of an existing host directory.
type CreateProjectRequest struct {
	// DisplayName overrides the folder label when nonblank.
	DisplayName string
	// OperationID identifies retries of this submission.
	OperationID string
	// ParentPath is the absolute directory chosen on the daemon host.
	ParentPath string
	// FolderName is a single new directory component.
	FolderName string
	// InitializeGit requests an empty Git repository instead of a plain directory.
	InitializeGit bool
	// RepositoryURL selects a remote clone instead of an empty directory.
	RepositoryURL mo.Option[string]
}

// ProvisionRequest describes one idempotent asynchronous worktree creation.
type ProvisionRequest struct {
	// OperationID is a client-generated idempotency key.
	OperationID string
	// ProjectKey identifies an already known project.
	ProjectKey string
	// ProjectPath resolves a new project from a folder instead of a key.
	ProjectPath string
	// BaseRef is the fully qualified observed starting ref.
	BaseRef string
	// BranchName is an optional explicit branch for new-branch mode.
	BranchName string
	// CheckoutDirectly chooses an existing local branch or tracks a remote branch.
	CheckoutDirectly bool
	// RunSetupScript enables the project's setup script unless explicitly false.
	RunSetupScript mo.Option[bool]
	// FetchBeforeCreate refreshes an explicitly selected remote tracking ref.
	FetchBeforeCreate bool
}

// ProvisionOperation is a compact status snapshot; full output is read separately.
type ProvisionOperation struct {
	// ID is the original client operation key.
	ID string
	// Phase describes current progress or the terminal outcome.
	Phase workspace.ProvisionPhase
	// Project is set after a newly created project has been registered.
	Project mo.Option[ProjectSummary]
	// Worktree is set on successful worktree provision.
	Worktree mo.Option[workspace.Worktree]
	// Err preserves the original provisioning and rollback failures.
	Err error
	// OutputBytes counts complete output written to a retained file.
	OutputBytes int64
	// OutputPreview is a short prefix of retained output.
	OutputPreview string
}

// RemoveRequest binds optional branch deletion to the exact reviewed branch tip.
type RemoveRequest struct {
	// ProjectKey identifies the owning project.
	ProjectKey string
	// WorktreeID identifies the checkout to remove.
	WorktreeID string
	// ForceDiscardUncommitted authorizes removal of tracked or untracked changes.
	ForceDiscardUncommitted bool
	// DeleteBranchName is the opt-in local branch to delete.
	DeleteBranchName string
	// ExpectedBranchOID is the tip reviewed by the operator.
	ExpectedBranchOID string
}

// RemoveResult distinguishes committed disk/registry removal from optional branch deletion.
type RemoveResult struct {
	// WorktreeID identifies the removed registry row.
	WorktreeID string
	// Removed means disk and SQLite removal have already completed.
	Removed bool
	// BranchDeleted indicates the requested CAS completed.
	BranchDeleted bool
	// BranchDeleteError preserves a post-commit branch failure for the operator.
	BranchDeleteError error
	// AffectedTaskIDs lists roots whose checkout state changed.
	AffectedTaskIDs []string
}

// WorktreeView combines a durable registration with live status and counts.
type WorktreeView struct {
	// Worktree is the registry row (or the main checkout path).
	workspace.Worktree
	// Checkout contains observed branch and worktree facts.
	Checkout workspace.CheckoutInfo
	// GitStatus is set only when full status was requested and available.
	GitStatus mo.Option[workspace.WorktreeGitStatus]
	// ChatCount counts active and archived chats associated with the checkout.
	ChatCount int
	// RunningCount counts managed chats with active work.
	RunningCount int
}

// ProjectWorktrees returns the pinned main checkout and registered linked checkouts.
type ProjectWorktrees struct {
	// Main is the project's canonical main checkout.
	Main WorktreeView
	// Worktrees lists live and cleanup-failed registry rows.
	Worktrees []WorktreeView
}

// LifecycleUsecase manages archived state and deletion at task or canonical project scope.
type LifecycleUsecase interface {
	ArchiveTask(context.Context, string, bool) ([]string, error)
	RestoreTask(context.Context, string) ([]string, error)
	ProjectSummary(context.Context, string) (LifecycleSummary, error)
	ArchiveProject(context.Context, string, bool) ([]string, error)
	RestoreProject(context.Context, string, mo.Option[[]string]) ([]string, error)
	DeleteTask(context.Context, string, bool) ([]string, error)
	DeleteProject(
		ctx context.Context,
		projectKey string,
		archivedOnly, stopActive, requireEmpty bool,
	) (ProjectDeletion, error)
	EmptyArchive(context.Context) ([]string, error)
}

// ProjectDeletion distinguishes deleted tasks from the project registry record.
type ProjectDeletion struct {
	// TaskIDs identifies the exact deleted roots.
	TaskIDs []string
	// Deleted indicates that the registry record itself was removed.
	Deleted bool
}

// ActiveWork counts work that requires explicit stop confirmation.
type ActiveWork struct {
	// RunningChats counts managed roots with an outstanding turn or action.
	RunningChats int
	// ActiveSubagents counts running, starting or reserved delegated sessions.
	ActiveSubagents int
	// ExternalActiveSessions counts external roots with active delegated work.
	ExternalActiveSessions int
}

// ActiveWorkConflictError reports live work rather than interrupting it without confirmation.
type ActiveWorkConflictError ActiveWork

// Error describes the lifecycle failure for operators.
func (ActiveWorkConflictError) Error() string {
	const message = "active work requires stop confirmation"
	return message
}

// LifecycleSummary reports unpaginated counts for a project's active and archived tasks.
type LifecycleSummary struct {
	// ActiveWork counts running work under roots outside Archive.
	ActiveWork
	// Project is the same grouping identity used in Workbench navigation.
	Project TaskProject
	// ActiveCount counts tasks outside Archive.
	ActiveCount int
	// ArchivedCount counts tasks in Archive.
	ArchivedCount int
	// Registered reports whether the project exists in the registry.
	Registered bool
	// ManagedWorktreesCount counts managed worktrees that still need cleanup.
	ManagedWorktreesCount int
	// ExternalWorktreesCount counts registered external worktrees.
	ExternalWorktreesCount int
}

// WorkbenchUsecase provides managed-only commands and receipt reconciliation.
type WorkbenchUsecase interface {
	Preview(context.Context, branch.Target) (branch.Scope, error)
	Stop(context.Context, string, branch.Scope, string) (chat.Receipt, branch.Scope, error)
	// LaunchOptions combines the current catalog and known host locations.
	LaunchOptions(context.Context) (LaunchOptions, error)
	ListDirectories(context.Context, string, bool, bool) (DirectoryListing, error)
	ResolveWorkspace(context.Context, Workspace) (Resolution, error)
	Execute(context.Context, Command) (chat.Receipt, error)
	Operation(context.Context, string) (chat.Receipt, error)
	MessageImage(context.Context, string, string) ([]byte, error)
}

// DirectoryEntry describes a child folder and its direct Git marker.
type DirectoryEntry struct {
	// Name is the directory base name.
	Name string
	// Path is the absolute host path of the directory.
	Path string
	// IsGit reports whether the directory directly contains a Git marker.
	IsGit bool
	// AlreadyAdded marks a folder matching an explicitly registered project.
	AlreadyAdded bool
}

// DirectoryListing contains one level of host navigation.
type DirectoryListing struct {
	// Path is the listed absolute directory path.
	Path string
	// HomePath is the daemon host's home directory.
	HomePath string
	// ParentPath is the parent directory when Path is not the filesystem root.
	ParentPath mo.Option[string]
	// IsRoot reports whether Path is a filesystem root.
	IsRoot bool
	// Entries lists the child directories within Path.
	Entries []DirectoryEntry
}

// LaunchOptions combines the current catalog and known host locations.
type LaunchOptions struct {
	// Configurations lists selectable agent configuration names.
	Configurations []string
	// Directories lists known host workspace directories.
	Directories []string
	// Workflows lists selectable workflow identifiers.
	Workflows []string
	// Revision identifies the catalog revision for optimistic concurrency.
	Revision string
}

type (
	// Workspace identifies the selection under review.
	Workspace struct {
		// CWD is the selected working directory path.
		CWD string
		// Configuration is the selected configuration name.
		Configuration string
		// Revision is the launch-options catalog revision.
		Revision string
		// WorktreeID is the registered checkout explicitly selected for this launch.
		WorktreeID mo.Option[string]
	}

	// Resolution is a reviewed physical target and its permitted workflows.
	Resolution struct {
		Workspace
		// PhysicalCWD is the resolved canonical path on the host.
		PhysicalCWD string
		// Workflows lists the workflow identifiers permitted for this target.
		Workflows []string
	}
)

// Command carries one operator intent, never arbitrary launch arguments.
type Command struct {
	// ID is the caller-supplied operation identifier for deduplication and reconciliation.
	ID string
	// Kind identifies the chat operation to perform.
	Kind string
	// Target identifies the task root for task-scoped commands.
	Target string

	// Workspace identifies the selection under review.
	Workspace Workspace
	// PhysicalCWD is the resolved canonical directory for task creation.
	PhysicalCWD string
	chat.Request
}

// CommandError describes a rejected request, not a post-admission failure.
type CommandError struct {
	// Cause is the underlying rejection error.
	Cause error
	// Field names the offending request field when applicable.
	Field string
	// Recovery provides actionable guidance to the operator.
	Recovery string
	// Conflict marks the rejection as an HTTP 409 state conflict.
	Conflict bool
	// Current carries the latest chat state when available.
	Current mo.Option[chat.State]
}

// Error returns the underlying cause message.
func (e CommandError) Error() string { return e.Cause.Error() }

// Unwrap returns the underlying cause error.
func (e CommandError) Unwrap() error { return e.Cause }

// MemoryUsecase reads conversation history and manages the derived index.
type MemoryUsecase interface {
	// Enabled reports whether session memory is enabled in the current configuration.
	Enabled() bool
	SearchHistory(context.Context, SearchRequest) (SearchResponse, error)
	FindInConversation(context.Context, FindRequest) (FindResponse, error)
	Status(context.Context, bool, mo.Option[string]) (StatusSnapshot, error)
	Rebuild(context.Context) error
}

// SettingsUsecase resolves and edits registered settings namespaces.
type SettingsUsecase interface {
	// ListGlobal resolves global settings, optionally limited to one namespace.
	ListGlobal(ctx context.Context, namespace mo.Option[settings.Namespace]) ([]settings.ResolvedNamespace, error)
	// UpdateGlobal patches explicit global values.
	UpdateGlobal(
		ctx context.Context,
		namespace settings.Namespace,
		patch settings.Patch,
	) (settings.ResolvedNamespace, error)
	// ResetGlobal removes all known global overrides for the namespace.
	ResetGlobal(ctx context.Context, namespace settings.Namespace) (settings.ResolvedNamespace, error)
	// ListProject resolves settings for a registered project.
	ListProject(
		ctx context.Context,
		projectKey string,
		namespace mo.Option[settings.Namespace],
	) ([]settings.ResolvedNamespace, error)
	// UpdateProject patches explicit values for a registered project.
	UpdateProject(
		ctx context.Context,
		projectKey string,
		namespace settings.Namespace,
		patch settings.Patch,
	) (settings.ResolvedNamespace, error)
	// ResetProject removes all known overrides in the project's namespace.
	ResetProject(
		ctx context.Context,
		projectKey string,
		namespace settings.Namespace,
	) (settings.ResolvedNamespace, error)
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=web -build_constraint=!integration

// File and session failures recognized by the Web Monitor API.
var (
	ErrFileGrantInvalid     = errors.New("invalid or expired file link")
	ErrFileNotFound         = errors.New("file not found")
	ErrFilePermissionDenied = errors.New("permission denied")
	ErrFileNonRegular       = errors.New("not a regular file")

	// ErrFilePreviewTooLarge reports that an HTML document exceeds the preview limit.
	ErrFilePreviewTooLarge = errors.New("HTML preview exceeds the size limit")
	// ErrFilePreviewUnsupported reports that the granted file is not valid previewable HTML.
	ErrFilePreviewUnsupported = errors.New("file is not previewable HTML")

	// ErrUnknownProject reports that the requested project key does not match any discovered project.
	ErrUnknownProject = errors.New("unknown project")
	// ErrUnknownWorktree reports that no ready checkout matches the requested worktree selector.
	ErrUnknownWorktree = errors.New("unknown worktree")
	// ErrUnknownTask reports an absent or non-root task identity.
	ErrUnknownTask = errors.New("unknown task")
	// ErrUnknownSession reports that the requested session ID does not exist.
	ErrUnknownSession = errors.New("unknown session")
)

// ReviewUsecase resolves the selected member before reading workspace data.
type ReviewUsecase interface {
	// Mentions finds paths relative to a verified directory.
	Mentions(context.Context, ReviewTarget, string) (Mentions, error)
	// Changes combines local status and optional Git history for the selected checkout.
	Changes(ctx context.Context, target ReviewTarget, base, commit mo.Option[string]) (Changes, error)
	// Diff reads one file without treating the expected root as authority.
	Diff(
		ctx context.Context,
		target ReviewTarget,
		root, path string,
		layer gitops.DiffLayer,
		base, commit mo.Option[string],
	) (ReviewDiff, error)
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

// GitPathSelectionCommand selects named paths or the whole checkout for a tracked path operation.
type GitPathSelectionCommand struct {
	TaskID    string            // Task owning the selected checkout.
	SessionID mo.Option[string] // Selected session, absent for the task root.
	Root      string            // Expected physical root of the selected checkout.
	Paths     []string          // Checkout-relative paths selected for the operation.
	All       bool              // Apply to the whole selected checkout instead of named paths.
}

// GitDeleteUntrackedCommand identifies the checkout and inputs for deleting confirmed untracked files.
type GitDeleteUntrackedCommand struct {
	TaskID    string            // Task owning the selected checkout.
	SessionID mo.Option[string] // Selected session, absent for the task root.
	Root      string            // Expected physical root of the selected checkout.
	Paths     []string          // Exact untracked leaf paths confirmed by the operator.
}

// GitCommitCommand identifies the checkout and inputs for committing staged changes with an optional follow-up push.
type GitCommitCommand struct {
	TaskID            string            // Task owning the selected checkout.
	SessionID         mo.Option[string] // Selected session, absent for the task root.
	Root              string            // Expected physical root of the selected checkout.
	Message           string            // User-approved commit message.
	ExpectedBranch    mo.Option[string] // Reviewed branch, if specified.
	ExpectedIndexHash string            // Fingerprint of the reviewed staged snapshot.
	Push              bool              // Push only after the local commit succeeds.
	Remote            mo.Option[string] // Explicit remote for a follow-up push, if supplied.
	DestinationBranch mo.Option[string] // Explicit branch for a follow-up push, if supplied.
	SetUpstream       bool              // Establish upstream tracking on successful publication.
}

// GitPushCommand identifies the checkout and inputs for pushing HEAD to an explicit destination.
type GitPushCommand struct {
	TaskID              string            // Task owning the selected checkout.
	SessionID           mo.Option[string] // Selected session, absent for the task root.
	Root                string            // Expected physical root of the selected checkout.
	Remote              string            // Configured destination remote.
	DestinationBranch   string            // Destination branch name on the remote.
	SetUpstream         bool              // Establish upstream tracking on successful publication.
	ForceWithLease      bool              // Allow a non-fast-forward push only with the supplied lease.
	ExpectedUpstreamOID mo.Option[string] // Previously reviewed destination tip, required for a lease push.
}

// GitFetchCommand identifies the checkout and inputs for refreshing remote refs without integrating changes.
type GitFetchCommand struct {
	TaskID    string            // Task owning the selected checkout.
	SessionID mo.Option[string] // Selected session, absent for the task root.
	Root      string            // Expected physical root of the selected checkout.
	Remote    mo.Option[string] // Selected remote, absent to use the checkout default.
}

// GitPullCommand identifies the checkout and inputs for a fast-forward-only pull.
type GitPullCommand struct {
	TaskID    string            // Task owning the selected checkout.
	SessionID mo.Option[string] // Selected session, absent for the task root.
	Root      string            // Expected physical root of the selected checkout.
}

// GitCheckoutCommand identifies the checkout and inputs for switching to or creating a local branch.
type GitCheckoutCommand struct {
	TaskID    string            // Task owning the selected checkout.
	SessionID mo.Option[string] // Selected session, absent for the task root.
	Root      string            // Expected physical root of the selected checkout.
	Branch    string            // Local branch to select.
	Create    bool              // Create the branch before switching.
}

// GitReviewQuery identifies the checkout and inputs for inspecting hosted review readiness and existing reviews.
type GitReviewQuery struct {
	TaskID    string            // Task owning the selected checkout.
	SessionID mo.Option[string] // Selected session, absent for the task root.
	Root      string            // Expected physical root of the selected checkout.
	Remote    mo.Option[string] // Selected remote, absent to use the checkout default.
	Source    mo.Option[string] // Selected source branch, if provided.
	Target    mo.Option[string] // Selected target branch, if provided.
}

// GitCreateReviewCommand identifies the checkout and inputs for submitting an explicitly approved hosted review.
type GitCreateReviewCommand struct {
	TaskID       string            // Task owning the selected checkout.
	SessionID    mo.Option[string] // Selected session, absent for the task root.
	Root         string            // Expected physical root of the selected checkout.
	Remote       mo.Option[string] // Selected remote, absent to use the checkout default.
	SourceBranch string            // Selected branch supplying changes.
	TargetBranch string            // Selected branch that would receive changes.
	Title        string            // User-approved title.
	Description  string            // User-approved review body.
	Draft        bool              // Submit as a draft.
}

// GitDraftCommitCommand identifies the checkout and inputs for drafting a message from staged changes.
type GitDraftCommitCommand struct {
	TaskID            string            // Task owning the selected checkout.
	SessionID         mo.Option[string] // Selected session, absent for the task root.
	Root              string            // Expected physical root of the selected checkout.
	ExpectedIndexHash string            // Fingerprint of the reviewed staged snapshot.
}

// GitDraftReviewCommand identifies the checkout and inputs for drafting review text for committed changes.
type GitDraftReviewCommand struct {
	TaskID       string            // Task owning the selected checkout.
	SessionID    mo.Option[string] // Selected session, absent for the task root.
	Root         string            // Expected physical root of the selected checkout.
	Remote       mo.Option[string] // Selected remote, absent to use the checkout default.
	SourceBranch string            // Selected branch supplying changes.
	TargetBranch string            // Selected branch that would receive changes.
}

// FileBrowserUsecase lists host and project paths for the Workbench.
type FileBrowserUsecase interface {
	TaskFileTree(ctx context.Context, taskID, path string, includeIgnored bool) (ProjectTreeResult, error)
	SearchTaskFiles(ctx context.Context, taskID, query string, includeIgnored bool) (ProjectSearchResult, error)
	ListHostEntries(
		ctx context.Context,
		path string,
		showHidden, dirsOnly bool,
		prefix mo.Option[string],
	) (HostEntriesResult, error)
}

// FileUsecase issues browser grants and serves files authorized by transcript or browser grants.
type FileUsecase interface {
	OpenBrowserFile(ctx context.Context, req OpenBrowserFileRequest) (FileInspectView, error)
	AvailableFiles(ctx context.Context, tokens []string) []string
	InspectFile(ctx context.Context, token string) (FileInspectView, error)
	OpenFile(ctx context.Context, token string) (OpenedFile, error)
	// OpenHTMLPreview returns the validated source for a sandboxed HTML response.
	OpenHTMLPreview(ctx context.Context, token string) (HTMLPreview, error)
}

// MonitorUsecase serves read-only fleet monitoring views and unified live streams.
type MonitorUsecase interface {
	ListTasks(context.Context, TasksQuery) (TasksPage, error)
	GetBoard(context.Context, BoardQuery) (BoardView, error)
	ListTaskOutcomes(context.Context) ([]TaskOutcome, error)
	GetTask(context.Context, TaskQuery) (TaskSnapshot, error)
	GetSessionDetail(ctx context.Context, query SessionQuery) (SessionDetailView, error)
	OpenStream(ctx context.Context, req StreamRequest) (TranscriptStream, error)
}

// ReloadUsecase triggers a daemon configuration reload.
type ReloadUsecase interface {
	Reload(ctx context.Context) (warning, err error)
}

// TranscriptStream delivers live fleet and watched-session updates for one SSE client.
type TranscriptStream interface {
	ReadNext(ctx context.Context) (StreamEvent, error)
	Close()
}

// TerminalUsecase manages task-scoped operator terminals.
type TerminalUsecase interface {
	// ListTerminals returns visible sessions and any reason launches are unavailable.
	ListTerminals(context.Context, ReviewTarget) (TerminalList, error)
	// CreateTerminal starts a new terminal tab.
	CreateTerminal(context.Context, CreateTerminalRequest) (TerminalSession, error)
	// AttachTerminal takes over interactive input and returns buffered and live output.
	AttachTerminal(context.Context, string, mo.Option[TerminalSize]) (TerminalAttachment, error)
	// CloseTerminal terminates and removes a terminal tab.
	CloseTerminal(context.Context, string) error
}

// TerminalAttachment owns one revocable interactive view of a terminal.
type TerminalAttachment interface {
	// Replay is a snapshot of output already buffered when the view attached.
	Replay() []byte
	// Events delivers ordered output and the process exit after replay, even if the shell already exited.
	Events() <-chan TerminalEvent
	// Write submits input while this attachment owns the terminal.
	Write(context.Context, []byte) error
	// Resize updates the terminal while this attachment owns it.
	Resize(context.Context, TerminalSize) error
	// Done closes when this attachment is invalidated.
	Done() <-chan struct{}
	// Detach releases the attachment without stopping the terminal.
	Detach()
}

// Package web serves the embedded Web Monitor SPA, Web REST API, and unified SSE stream.
package web

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// QuotaSubscriptionView projects one subscription and its optional details.
type QuotaSubscriptionView struct {
	// ID identifies the subscription in operator preferences.
	ID string
	// Name is the full display name.
	Name string
	// ShortName labels the compact summary.
	ShortName string
	// Enabled reports whether the subscription is monitored.
	Enabled bool
	// Plan is the reported subscription plan.
	Plan mo.Option[string]
	// UpdatedAt is the time of the last successful snapshot.
	UpdatedAt mo.Option[time.Time]
	// HasError signals a failed probe even in a summary.
	HasError bool
	// SummaryWindows contains the selected bottleneck windows.
	SummaryWindows []quota.Window
	// Credits contains reported credits when detail was requested.
	Credits mo.Option[quota.Credits]
	// Error contains the complete probe diagnostic when detail was requested.
	Error mo.Option[string]
	// Groups contains the full quota breakdown when detail was requested.
	Groups []quota.Group
}

// QuotaView combines quota preferences and cached subscription data.
type QuotaView struct {
	// DisplayMode specifies the orientation of quota indicators.
	DisplayMode quota.DisplayMode
	// UpdatedAt is the newest successful snapshot across enabled subscriptions.
	UpdatedAt mo.Option[time.Time]
	// Refreshing reports whether an enabled subscription has a probe in progress.
	Refreshing bool
	// DisabledSubscriptions contains all saved disabled subscription IDs.
	DisabledSubscriptions []string
	// Subscriptions contains the visible subscription entries.
	Subscriptions []QuotaSubscriptionView
}

// QuotaUsecase supplies cached quota and accepts asynchronous refresh requests.
type QuotaUsecase interface {
	// GetQuota reads a summary or full details without probing providers.
	GetQuota(ctx context.Context, detail bool) (QuotaView, error)
	// RefreshQuota schedules a refresh without waiting for probes.
	RefreshQuota(ctx context.Context) error
}

// ProjectGroupUsecase manages the durable project-group catalog.
type ProjectGroupUsecase interface {
	// ListProjectGroups reads the catalog and workspace ungrouped totals.
	ListProjectGroups(context.Context) (ProjectGroupCatalog, error)
	// CreateProjectGroup creates a uniquely named project group.
	CreateProjectGroup(context.Context, string) (ProjectGroupSummary, error)
	// UpdateProjectGroup renames an existing project group.
	UpdateProjectGroup(context.Context, string, string) (ProjectGroupSummary, error)
	// DeleteProjectGroup deletes a project group and clears only its memberships.
	DeleteProjectGroup(context.Context, string) (DeleteProjectGroupResult, error)
}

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
	CheckoutStatusUsecase
	UpdateProjectMemory(context.Context, string, bool) (ProjectMemoryReceipt, error)
	ListProjects(context.Context) ([]ProjectSummary, error)
	InspectPath(context.Context, string) (ProjectSummary, error)
	// AddProject registers a path with an optional user-facing label and group IDs.
	AddProject(context.Context, string, string, []string) (ProjectSummary, error)
	GetProject(context.Context, string) (ProjectSummary, error)
	// UpdateProjectGeneral atomically updates a project's display name, group memberships, or both.
	UpdateProjectGeneral(context.Context, string, UpdateProjectGeneralRequest) (ProjectSummary, error)
	UpdateSetupScript(context.Context, string, string) (ProjectSummary, error)
	ProjectRefs(context.Context, string) (ProjectRefs, error)
	PathRefs(context.Context, string) (ProjectRefs, error)
	FetchProjectRefs(context.Context, string, mo.Option[string]) (ProjectRefs, error)
	FetchPathRefs(context.Context, string, mo.Option[string]) (ProjectRefs, error)
	ListAllWorktrees(context.Context) ([]WorktreeView, error)
	ListProjectWorktrees(context.Context, string, bool, bool) (ProjectWorktrees, error)
	StartProject(context.Context, CreateProjectRequest) (ProvisionOperation, error)
	StartProvision(context.Context, ProvisionRequest) (ProvisionOperation, error)
	GetOperation(context.Context, string) (ProvisionOperation, error)
	OpenOperationOutput(string) (io.ReadCloser, error)
	CancelOperation(context.Context, string) (ProvisionOperation, error)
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
	// GroupIDs lists sorted durable project group IDs assigned to this project.
	GroupIDs []string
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
	// GroupIDs optionally assigns the created project to durable project groups.
	GroupIDs []string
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
	// ActiveChatCount excludes archived chats from the workspace row.
	ActiveChatCount int
	// RunningCount counts managed chats with active work.
	RunningCount int
}

// UnregisteredWorktreeView describes a live checkout without a registry row.
type UnregisteredWorktreeView struct {
	ProjectKey      string                                 // Registered repository.
	Path            string                                 // Canonical live path.
	Branch          mo.Option[string]                      // Absent when detached.
	Detached        bool                                   // HEAD is not on a local branch.
	Importable      bool                                   // Eligible for explicit registration.
	ActiveChatCount int                                    // Unarchived root chats.
	RunningCount    int                                    // Active work among those chats.
	GitStatus       mo.Option[workspace.WorktreeGitStatus] // Optional display-only status.
}

// ProjectWorktrees returns the pinned main checkout and registered linked checkouts.
type ProjectWorktrees struct {
	Unregistered      []UnregisteredWorktreeView // Live siblings outside the registry.
	UnregisteredError mo.Option[string]          // Discovery failure independent of registry reads.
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
	// EmptyArchive deletes archived roots in the confirmed group scope (or all archived roots when unscoped).
	EmptyArchive(context.Context, projectgroup.Filter, mo.Option[string]) ([]string, error)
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
	// WorkflowOptions lists permitted workflows and descriptions without directory scans or model probes.
	WorkflowOptions(context.Context) (WorkflowOptions, error)
	// RefreshOrchestrator probes one orchestrator's model catalog against a revision-fenced publication.
	RefreshOrchestrator(context.Context, string, string) (LaunchOrchestrator, error)
	// RefreshChatModels refreshes one managed chat's model catalog and returns its updated state and refresh support.
	RefreshChatModels(context.Context, string) (chat.State, bool, error)
	ListDirectories(context.Context, string, bool, bool) (DirectoryListing, error)
	ResolveWorkspace(context.Context, Workspace) (Resolution, error)
	Execute(context.Context, Command) (chat.Receipt, error)
	Operation(context.Context, string) (chat.Receipt, error)
	// MessageImage loads one stored image scoped to its conversation.
	MessageImage(context.Context, string, string) (chat.ImageBlob, error)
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

// WorkflowOption pairs a permitted workflow identifier with its human-readable description.
type WorkflowOption struct {
	// ID is the stable workflow identifier.
	ID string
	// Description is the human-readable workflow summary.
	Description string
}

// WorkflowOptions lists permitted workflows and descriptions pinned to one catalog revision.
type WorkflowOptions struct {
	// Revision identifies the catalog revision for optimistic concurrency.
	Revision string
	// Workflows lists permitted workflows with their descriptions.
	Workflows []WorkflowOption
}

// LaunchOrchestrator describes one managed orchestrator's cached model catalog and launch defaults.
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

// LaunchOptions combines the current catalog and known host locations.
type LaunchOptions struct {
	// Configurations lists selectable agent configuration names.
	Configurations []string
	// Orchestrators lists per-configuration launch catalogs, defaults, and refresh capabilities.
	Orchestrators []LaunchOrchestrator
	// Directories lists known host workspace directories.
	Directories []string
	// Workflows lists selectable workflow identifiers.
	Workflows []string
	// WorkflowOptions lists selectable workflows with human-readable descriptions.
	WorkflowOptions []WorkflowOption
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
		// WorkflowOptions lists permitted workflows with human-readable descriptions.
		WorkflowOptions []WorkflowOption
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

// UpstreamError reports a failure from an upstream assistant CLI or live session refresh.
type UpstreamError struct {
	// Cause is the sanitized upstream failure returned by the driver or live session.
	Cause error
}

// Error returns the underlying upstream failure text.
func (e UpstreamError) Error() string { return e.Cause.Error() }

// Unwrap returns the underlying upstream failure error.
func (e UpstreamError) Unwrap() error { return e.Cause }

// MemoryUsecase reads conversation history and manages the derived index.
type MemoryUsecase interface {
	// Enabled reports whether session memory is enabled in the current configuration.
	Enabled() bool
	SearchHistory(context.Context, SearchRequest) (SearchResponse, error)
	// BlockReferences returns settled blocks at a visible row, without transcript text.
	BlockReferences(context.Context, string, int64, int) ([]BlockReference, error)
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

// MonitorDemandUsecase owns live stream interests and admits automatic Git reads.
type MonitorDemandUsecase interface {
	AutomaticGitUsecase
	// ReplaceMonitorDemand accepts a revision before target resolution begins.
	ReplaceMonitorDemand(ctx context.Context, demand MonitorDemand) error
}

// File and session failures recognized by the Web Monitor API.
var (
	ErrFileGrantInvalid     = errors.New("invalid or expired file link")
	ErrFileNotFound         = errors.New("file not found")
	ErrFilePermissionDenied = errors.New("permission denied")
	ErrFileProtectedPath    = errors.New("protected path")
	ErrFileNonRegular       = errors.New("not a regular file")
	ErrFilePayloadTooLarge  = errors.New("file content exceeds the size limit")
	ErrFileTooLarge         = errors.New("target file exceeds the editable size limit")
	ErrFileInvalidContent   = errors.New("file content must be valid UTF-8 without NUL bytes")
	ErrBinaryFile           = errors.New("target file is not editable UTF-8 text")
	ErrFileConflict         = errors.New("file changed on disk before save")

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
	// ErrUnknownOrchestrator reports an orchestrator configuration absent from the active catalog.
	ErrUnknownOrchestrator = errors.New("unknown orchestrator")
	// ErrArchiveScopeChanged reports that archived tasks in the requested group scope changed before admission.
	ErrArchiveScopeChanged = errors.New("archive scope changed; refresh and confirm again")
	// ErrUnknownSession reports that the requested session ID does not exist.
	ErrUnknownSession = errors.New("unknown session")
)

// File blame failures recognized by the Web Monitor API.
var (
	ErrBlameUnsupportedFile     = errors.New("file is not a bounded source preview")
	ErrBlameIncompatibleContent = errors.New("source rows do not match Git blame")
	ErrBlameNotInRepository     = errors.New("file is not in a Git repository")
	ErrBlameUntracked           = errors.New("file is not tracked by Git")
	ErrBlameNoCommits           = errors.New("repository has no commits yet")
	ErrBlameGitUnavailable      = errors.New("host Git executable is unavailable")
	ErrBlameTimeout             = errors.New("timed out while checking Git blame")
	ErrBlameCommandFailed       = errors.New("could not compute Git blame")
)

// MonitorUsecase serves read-only fleet monitoring views and unified live streams.
type MonitorUsecase interface {
	// GetSteering reads a pinned continuation of unposted corrections.
	GetSteering(context.Context, SteeringQuery) (SteeringPage, error)
	CheckoutObservationUsecase
	ListTasks(context.Context, TasksQuery) (TasksPage, error)
	GetBoard(context.Context, BoardQuery) (BoardView, error)
	// ListTaskOutcomes reads the settlement and attention marks with their continuity cut.
	ListTaskOutcomes(context.Context) (TaskOutcomes, error)
	GetTask(context.Context, TaskQuery) (TaskSnapshot, error)
	// GetTaskActivityDetail reads the logical tool associated with a managed activity cursor.
	GetTaskActivityDetail(ctx context.Context, taskID string, cursor int64) (TaskActivityDetail, error)
	GetSessionDetail(ctx context.Context, query SessionQuery) (SessionDetailView, error)
	// GetSessionEntryDetail reads a tool at the exact cursor and slot within a session.
	GetSessionEntryDetail(ctx context.Context, sessionID string, cursor int64, slot int) (SessionEntryDetail, error)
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

// PromptSuggestion is the latest poll result for one managed chat.
type PromptSuggestion struct {
	Suggestion string // User-editable draft, empty when unavailable.
	TurnID     string // Durable attempt that supplied the context.
	Pending    bool   // Whether the composer should poll again.
}

// PromptSuggestionUsecase starts or polls background generation.
type PromptSuggestionUsecase interface {
	// Request coalesces demand for the same chat.
	Request(ctx context.Context, chatID string) PromptSuggestion
}

// ChatTitleStatus reports eligible chat title backends, prompt framing, and any recent failure.
type ChatTitleStatus struct {
	// Backends lists eligible configured backends and their live availability.
	Backends []domaintextgen.Backend
	// PromptTemplate supplies the single-source prompt framing segments.
	PromptTemplate domainchattitle.Template
	// LastFailure holds the most recent failed background generation attempt when present.
	LastFailure mo.Option[domainchattitle.Failure]
}

// ChatTitleUsecase reads status diagnostics and eligible backends for automatic chat title generation.
type ChatTitleUsecase interface {
	// ChatTitleStatus returns eligible backends, prompt template segments, and any recent failure.
	ChatTitleStatus(ctx context.Context) ChatTitleStatus
}

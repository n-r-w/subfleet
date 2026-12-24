// Package web serves the embedded Web Monitor SPA, Web REST API, and unified SSE stream.
package web

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// LifecycleUsecase manages archived state and deletion at task or canonical project scope.
type LifecycleUsecase interface {
	ArchiveTask(context.Context, string, bool) ([]string, error)
	RestoreTask(context.Context, string) ([]string, error)
	ProjectSummary(context.Context, string) (LifecycleSummary, error)
	ArchiveProject(context.Context, string, bool) ([]string, error)
	RestoreProject(context.Context, string, mo.Option[[]string]) ([]string, error)
	DeleteTask(context.Context, string, bool) ([]string, error)
	DeleteProject(ctx context.Context, projectKey string, archivedOnly, stopActive bool) ([]string, error)
	EmptyArchive(context.Context) ([]string, error)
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
	// ErrUnknownTask reports an absent or non-root task identity.
	ErrUnknownTask = errors.New("unknown task")
	// ErrUnknownSession reports that the requested session ID does not exist.
	ErrUnknownSession = errors.New("unknown session")
)

// ReviewUsecase resolves the selected member before reading workspace data.
type ReviewUsecase interface {
	Mentions(context.Context, ReviewTarget, string) (Mentions, error)
	Changes(context.Context, ReviewTarget) (Changes, error)
	Diff(context.Context, ReviewTarget, string, string) (review.Diff, error)
}

// FileUsecase inspects and opens only transcript-authorized files.
type FileUsecase interface {
	AvailableFiles(ctx context.Context, tokens []string) []string
	InspectFile(ctx context.Context, token string) (FileInspectView, error)
	OpenFile(ctx context.Context, token string) (OpenedFile, error)
	// OpenHTMLPreview returns the validated source for a sandboxed HTML response.
	OpenHTMLPreview(ctx context.Context, token string) (HTMLPreview, error)
}

// MonitorUsecase serves read-only fleet monitoring views and unified live streams.
type MonitorUsecase interface {
	ListTasks(context.Context, TasksQuery) (TasksPage, error)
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

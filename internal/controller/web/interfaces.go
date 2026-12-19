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

// WorkbenchUsecase provides managed-only commands and receipt reconciliation.
type WorkbenchUsecase interface {
	Preview(context.Context, branch.Target) (branch.Scope, error)
	Stop(context.Context, string, branch.Scope, string) (chat.Receipt, branch.Scope, error)
	// LaunchOptions combines the current catalog and known host locations.
	LaunchOptions(context.Context) (LaunchOptions, error)
	ListDirectories(context.Context, string, bool) (DirectoryListing, error)
	ResolveWorkspace(context.Context, Workspace) (Resolution, error)
	Execute(context.Context, Command) (chat.Receipt, error)
	Operation(context.Context, string) (chat.Receipt, error)
	MessageImage(context.Context, string, string) ([]byte, error)
}

// DirectoryEntry describes a child folder and its direct Git marker.
type DirectoryEntry struct {
	Name, Path string
	IsGit      bool
}

// DirectoryListing contains one level of host navigation.
type DirectoryListing struct {
	Path, HomePath string
	ParentPath     mo.Option[string]
	IsRoot         bool
	Entries        []DirectoryEntry
}

// LaunchOptions combines the current catalog and known host locations.
type LaunchOptions struct {
	Configurations, Directories, Workflows []string
	Revision                               string
}
type (

	// Workspace identifies the selection under review.
	Workspace struct{ CWD, Configuration, Revision string }

	// Resolution is a reviewed physical target and its permitted workflows.
	Resolution struct {
		Workspace
		PhysicalCWD string
		Workflows   []string
	}
)

// Command carries one operator intent, never arbitrary launch arguments.
type Command struct {
	ID, Kind, Target string

	// Workspace identifies the selection under review.
	Workspace   Workspace
	PhysicalCWD string
	chat.Request
}

// CommandError describes a rejected request, not a post-admission failure.
type CommandError struct {
	Cause           error
	Field, Recovery string
	Conflict        bool
	Current         mo.Option[chat.State]
}

func (e CommandError) Error() string { return e.Cause.Error() }
func (e CommandError) Unwrap() error { return e.Cause }

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=web -build_constraint=!integration

// File and session failures recognized by the Web Monitor API.
var (
	ErrFileGrantInvalid     = errors.New("invalid or expired file link")
	ErrFileNotFound         = errors.New("file not found")
	ErrFilePermissionDenied = errors.New("permission denied")
	ErrFileNonRegular       = errors.New("not a regular file")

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
}

// MonitorUsecase serves read-only fleet monitoring views and unified live streams.
type MonitorUsecase interface {
	ListTasks(context.Context, TasksQuery) (TasksPage, error)
	ListTaskOutcomes(context.Context) ([]TaskOutcome, error)
	GetTask(context.Context, TaskQuery) (TaskSnapshot, error)
	ListProjects(ctx context.Context) ([]ProjectSummary, error)
	ListProjectSessions(ctx context.Context, query ProjectSessionsQuery) (ProjectSessionsPage, error)
	GetSessionDetail(ctx context.Context, sessionID string) (SessionDetailView, error)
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

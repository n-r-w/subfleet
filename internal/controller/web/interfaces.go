// Package web serves the embedded Web Monitor SPA, Web REST API, and unified SSE stream.
package web

import (
	"context"
	"errors"
)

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

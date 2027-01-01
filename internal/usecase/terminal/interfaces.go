package terminal

import (
	"context"
	"errors"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=terminal -build_constraint=!integration

// DirectoryResolver separates recorded checkout scope from live launch policy.
type DirectoryResolver interface {
	// VerifyTaskTerminalDirectory verifies the registered checkout and any additional member identity.
	VerifyTaskTerminalDirectory(context.Context, string, mo.Option[string]) (string, error)
	// TaskTerminalScope returns the task's recorded working directory.
	TaskTerminalScope(context.Context, string) (string, error)
	// VerifySessionDirectory verifies the selected member's recorded origin.
	VerifySessionDirectory(context.Context, string, mo.Option[string]) (string, error)
	// ProjectCheckoutScope returns the recorded project checkout directory without probing disk.
	ProjectCheckoutScope(ctx context.Context, projectKey string, worktreeID mo.Option[string]) (string, error)
	// ResolveTaskWorktreePath verifies a live worktree against the task repository.
	ResolveTaskWorktreePath(ctx context.Context, taskID, worktreePath string) (string, error)
	// ResolveProjectCheckoutDirectory verifies the selected project checkout.
	ResolveProjectCheckoutDirectory(
		ctx context.Context,
		projectKey string,
		worktreeID, worktreePath mo.Option[string],
	) (string, error)
	// CheckLaunchGuarded reports whether the directory is excluded from new launches.
	CheckLaunchGuarded(ctx context.Context, cwd string) (bool, error)
}

var (
	// ErrUnknownTask indicates that the reader could not find a visible task.
	ErrUnknownTask = errors.New("unknown task")
	// ErrUnknownSession indicates that the selected session is not a member of the task.
	ErrUnknownSession = errors.New("unknown session")
)

// SessionOriginReader resolves a session only within its owning task.
type SessionOriginReader interface {
	// TaskSessionOrigin returns a visible member’s recorded origin, ErrUnknownTask, or ErrUnknownSession.
	TaskSessionOrigin(ctx context.Context, taskID, sessionID string) (SessionOrigin, error)
}

// SessionOrigin is the launch-time directory and Git identity of a task member.
type SessionOrigin struct {
	// PhysicalCWD is the canonical working directory recorded at launch.
	PhysicalCWD string
	// GitCommonDir records repository identity when available.
	GitCommonDir mo.Option[string]
}

// PTYRunner starts a shell whose lifetime is independent of request cancellation.
type PTYRunner interface {
	// Start launches a terminal in the verified directory.
	Start(context.Context, PTYSpec) (PTYProcess, error)
}

// PTYSpec specifies the working directory and initial dimensions.
type PTYSpec struct {
	// Dir is the verified physical working directory.
	Dir string
	// Cols is the initial character width.
	Cols uint16
	// Rows is the initial character height.
	Rows uint16
}

// PTYProcess is a concurrently usable shell and its PTY master.
type PTYProcess interface {
	// Shell returns the executable used to launch the session.
	Shell() string
	// Read receives shell output and returns io.EOF when the output ends normally or the PTY closes.
	Read([]byte) (int, error)
	// Write sends input, interrupting a pending write when ctx is canceled.
	Write(context.Context, []byte) (int, error)
	// Resize updates the character dimensions.
	Resize(cols, rows uint16) error
	// Wait returns the leader's exit code; nonzero exit is not an I/O error.
	Wait() (int, error)
	// Close interrupts I/O and terminates and reaps the owned leader.
	Close() error
}

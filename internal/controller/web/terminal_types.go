package web

import (
	"errors"
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"
)

// Terminal-specific operation errors; directory errors reuse file browser policy outcomes.
var (
	// ErrUnknownTerminal reports an absent terminal ID.
	ErrUnknownTerminal = errors.New("unknown terminal")
	// ErrTerminalLimit reports that no more sessions may be created in the scope or daemon.
	ErrTerminalLimit = errors.New("terminal session limit reached")
	// ErrTerminalInvalidInput reports invalid client input.
	ErrTerminalInvalidInput = errors.New("invalid terminal input")
	// ErrTerminalDetached reports that the attachment no longer owns input.
	ErrTerminalDetached = errors.New("terminal attachment ended")
	// ErrTerminalExited reports that the shell no longer accepts input.
	ErrTerminalExited = errors.New("terminal has exited")
	// ErrTerminalShutdown reports that the daemon stopped admitting terminals.
	ErrTerminalShutdown = errors.New("terminal service is shutting down")
)

// TerminalTarget selects a task and optionally a specific member's directory.
type TerminalTarget struct {
	// TaskID is the owning task.
	TaskID string
	// SessionID selects a visible member of that task.
	SessionID mo.Option[string]
}

// TerminalSize is a requested character grid; zero omits an initial dimension.
type TerminalSize struct {
	// Cols is the requested character width.
	Cols int32
	// Rows is the requested character height.
	Rows int32
}

// Default and supported terminal grid dimensions.
const (
	defaultTerminalCols = 80
	defaultTerminalRows = 24
	minTerminalCols     = 10
	maxTerminalCols     = 500
	minTerminalRows     = 2
	maxTerminalRows     = 200
)

// Dimensions returns defaulted, clamped values suitable for a PTY resize.
func (s TerminalSize) Dimensions() (columns, lines uint16) {
	cols := lo.CoalesceOrEmpty(s.Cols, defaultTerminalCols)
	rows := lo.CoalesceOrEmpty(s.Rows, defaultTerminalRows)
	cols = lo.Clamp(cols, minTerminalCols, maxTerminalCols)
	rows = lo.Clamp(rows, minTerminalRows, maxTerminalRows)
	return uint16(cols), uint16(rows) //nolint:gosec // Both values are clamped to positive uint16 ranges.
}

// CreateTerminalRequest specifies the target and initial character grid.
type CreateTerminalRequest struct {
	// Target selects the task directory or one of its members.
	Target TerminalTarget
	// Size controls the initial character grid.
	Size TerminalSize
}

// TerminalStatus describes whether a terminal is still accepting input.
type TerminalStatus string

// Terminal lifecycle statuses.
const (
	TerminalRunning TerminalStatus = "running"
	TerminalExited  TerminalStatus = "exited"
)

// TerminalSession is the public metadata for a terminal tab.
type TerminalSession struct {
	// ID is the opaque terminal identifier.
	ID string
	// TaskID is the owning task.
	TaskID string
	// CWD is the recorded directory.
	CWD string
	// Title distinguishes tabs within a scope.
	Title string
	// Shell is the executable path.
	Shell string
	// Status describes the leader's state.
	Status TerminalStatus
	// ExitCode is present after the leader exits and output drains.
	ExitCode mo.Option[int]
	// CreatedAt is the launch time.
	CreatedAt time.Time
}

// TerminalList describes a scope and its current terminal tabs.
type TerminalList struct {
	// CWD is present if a working directory was recorded.
	CWD mo.Option[string]
	// Sessions lists the current tabs in creation order.
	Sessions []TerminalSession
	// LaunchError explains why a new shell cannot currently start.
	LaunchError error
}

// TerminalEvent holds either an output chunk or the final exit code.
type TerminalEvent struct {
	// Output is a chunk of raw PTY bytes.
	Output []byte
	// ExitCode marks the final event.
	ExitCode mo.Option[int]
}

// Package watch observes the local Operator API in an interactive terminal.
package watch

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=watch

// ErrDenied reports an Operator rejection that invalidates previously visible data.
var ErrDenied = errors.New("operator access denied")

// ErrStartupCanceled reports that startup directory discovery was canceled before opening the TUI.
var ErrStartupCanceled = errors.New("watch startup canceled")

// Usecase opens a scoped watch session for a local working directory.
type Usecase interface {
	Open(ctx context.Context, cwd string) (Session, error)
}

// Session queries scoped Operator snapshots and opens live session journals.
type Session interface {
	PhysicalCWD() string
	ListSessions(ctx context.Context) ([]viewdata.Session, error)
	ListRuns(ctx context.Context) ([]viewdata.WorkflowRun, error)
	ListErrors(ctx context.Context) ([]viewdata.WorkflowError, error)
	OpenJournal(sessionID string) Journal
}

// Journal projects one session's event stream into transcript snapshots and tracks its applied cursor.
type Journal interface {
	Cursor() int64
	Snapshot() viewdata.HistorySnapshot
	Subscribe(ctx context.Context) Subscription
}

// Subscription delivers batches of journal updates from one live stream.
type Subscription interface {
	Receive() Batch
	Close()
}

// Batch carries one ready set of journal updates, quiet-journal admission, or a terminal error.
type Batch struct {
	// Apply commits the buffered journal mutations when non-nil.
	Apply func()
	// Admitted reports that the server accepted a quiet journal stream without new events.
	Admitted bool
	// Err holds the terminal or transport error that ended this receive, if any.
	Err error
	// Closed reports that the underlying stream ended cleanly.
	Closed bool
}

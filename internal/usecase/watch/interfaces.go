// Package watch implements scoped Operator watch sessions, journal subscriptions, and transcript projection.
package watch

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=watch -build_constraint=!integration

// ErrScopeDenied invalidates cached data for the rejected scope.
var ErrScopeDenied = errors.New("watch scope denied")

// Scope holds the resolved physical working directory and optional Git common directory for watch.
type Scope struct {
	PhysicalCWD  string
	GitCommonDir mo.Option[string]
}

// ScopeResolver resolves the physical working directory and Git repository identity for watch.
type ScopeResolver interface {
	ResolveScope(ctx context.Context, cwd string) (Scope, error)
}

// ClientOpener opens a scoped Operator API client for one resolved watch scope.
type ClientOpener interface {
	Open(physicalCWD string, gitCommonDir mo.Option[string]) (OperatorClient, error)
}

// OperatorClient queries scoped Operator collections and opens live session event streams.
type OperatorClient interface {
	ListSessions(ctx context.Context) ([]Session, error)
	ListRuns(ctx context.Context) ([]WorkflowRun, error)
	ListErrors(ctx context.Context) ([]WorkflowError, error)
	Subscribe(ctx context.Context, sessionID string, afterSeq int64) Subscription
}

// Subscription delivers batches of committed history events from one journal.
type Subscription interface {
	Receive() Batch
	Close()
}

// Batch collects ready events, quiet-journal admission, or terminal error from one Subscription.
type Batch struct {
	Events   []execution.HistoryEvent
	Admitted bool
	Err      error
	Closed   bool
}

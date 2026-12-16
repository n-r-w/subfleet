// Package watch implements scoped Operator watch sessions, journal subscriptions, and transcript projection.
package watch

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=watch -build_constraint=!integration

const (
	statusForbidden = 403
	statusNotFound  = 404
)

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

// Subscription delivers batches of raw Operator history events from one SSE stream.
type Subscription interface {
	Receive() Batch
	Close()
}

// Batch collects ready events, quiet-journal admission, or terminal error from one Subscription.
type Batch struct {
	Events   []HistoryEvent
	Admitted bool
	Err      error
	Closed   bool
}

// RejectionError records a non-success Operator API response including the daemon's diagnostic.
type RejectionError struct {
	Status int
	Detail string
}

// Error formats the status and original diagnostic for the operator.
func (r *RejectionError) Error() string {
	const diagnosticFormat = "HTTP %d: %s"
	return fmt.Sprintf(diagnosticFormat, r.Status, r.Detail)
}

// isDenied reports whether err is an Operator rejection that invalidates previously visible data.
func isDenied(err error) bool {
	r, ok := errors.AsType[*RejectionError](err)
	return ok && (r.Status == statusForbidden || r.Status == statusNotFound)
}

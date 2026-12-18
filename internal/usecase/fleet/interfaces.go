// Package fleet coordinates reviewed branch cancellation across independent executions.
package fleet

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// Execution serializes admission, worker ownership and durable member completion.
type Execution interface {
	InspectBranch(context.Context, branch.Target) (branch.Scope, error)
	Fence(context.Context, chat.Intent, branch.Scope) (chat.Receipt, branch.Scope, error)
	InterruptMember(context.Context, branch.Node)
	Outstanding(context.Context) ([]branch.Node, error)
}

// Package workspace persists the project and worktree registry.
package workspace

import (
	"context"
	"database/sql"

	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// CheckoutWorkStore inspects execution in the same writer decision as checkout removal.
type CheckoutWorkStore interface {
	InspectCheckoutWork(context.Context, *sql.Tx, string, string) (CheckoutWork, error)
	AdmitCheckoutDrain(context.Context, *sql.Tx, string, string) (wsuc.CheckoutDrain, error)
	ManagedChatRunning(context.Context, *sql.Tx, string) (bool, error)
	CheckoutTaskIDs(context.Context, *sql.Tx, string, string) ([]string, error)
}

// CheckoutWork describes activity and retained resources associated with a checkout.
type CheckoutWork struct {
	// RunningChats counts managed chats with active work.
	RunningChats int
	// ActiveSubagents counts active sessions and launch reservations in the checkout.
	ActiveSubagents int
	// AffectedTaskIDs lists navigation roots affected by removal.
	AffectedTaskIDs []string
	// IdleTaskIDs lists managed chats that may retain idle handles.
	IdleTaskIDs []string
	// FailedTaskIDs lists chats whose process-local close fence still needs verification.
	FailedTaskIDs []string
	// IdleSessionIDs lists inactive sessions retaining resources.
	IdleSessionIDs []string
}

// CheckIdle refuses removal while execution is active in the checkout.
func (w CheckoutWork) CheckIdle() error {
	if w.RunningChats+w.ActiveSubagents != 0 {
		return &wsuc.ActiveWorkError{
			RunningChats:    w.RunningChats,
			ActiveSubagents: w.ActiveSubagents,
		}
	}
	return nil
}

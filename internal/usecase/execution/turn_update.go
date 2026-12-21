package execution

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// AssignmentDisposition specifies how one event changes outstanding workflow guidance.
type AssignmentDisposition uint8

const (
	// AssignmentKeep leaves pending and deferred guidance unchanged.
	AssignmentKeep AssignmentDisposition = iota
	// AssignmentClearPending drops only the pending assignment.
	AssignmentClearPending
	// AssignmentDeferPending moves pending guidance to deferred, retaining any existing deferral if none is pending.
	AssignmentDeferPending
	// AssignmentDelivered clears both obligations after guided input.
	AssignmentDelivered
)

// TurnUpdate commits one ordered event, the resulting view, and any terminal result together.
type TurnUpdate struct {
	FailedAssignment  mo.Option[string]                 // Workflow run ID to mark failed when this turn ends.
	View              delegation.View                   // Resulting session view after applying this event.
	Event             execution.EventKind               // Ordered journal event kind being committed.
	BackendID         string                            // Native backend conversation ID bound by this event.
	Prompt            string                            // Prompt text recorded for accepted or queued turns.
	Assignment        AssignmentDisposition             // Effect of this event on pending workflow guidance.
	Progress          execution.Progress                // Normalized progress item for Output events.
	Detail            error                             // Additional diagnostic preserved for operators.
	SubmissionFailure mo.Option[execution.FailureError] // Candidate failure when rejecting an uncommitted turn.
	Binding           PreparedLaunch                    // Updated driver binding saved on LaunchBound events.
	DriverState       DriverState                       // Opaque driver runtime or checkpoint update.
	PaneScreen        string                            // Operator-only terminal snapshot captured on failure.
	PromptNumber      int64                             // Latest accepted prompt number after this update.
	EventPromptNumber int64                             // Prompt number to which this event is attributed.
	At                time.Time                         // Timestamp when the update was created.
	StartedAt         time.Time                         // Timestamp when the active turn started.
	ConsumeDelivery   bool                              // Whether this stop-owned outcome is delivered in the same commit.
}

// RecordsResult reports whether this update closes a prompt with a terminal result.
func (u TurnUpdate) RecordsResult() bool {
	return u.Event == execution.TurnFinished || u.Event == execution.SteeringFailed
}

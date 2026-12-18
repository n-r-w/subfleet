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
	FailedAssignment  mo.Option[string]
	View              delegation.View
	Event             execution.EventKind
	BackendID         string
	Prompt            string
	Assignment        AssignmentDisposition
	Progress          execution.Progress
	Detail            error
	SubmissionFailure mo.Option[execution.FailureError]
	Binding           PreparedLaunch
	DriverState       DriverState
	PaneScreen        string
	PromptNumber      int64
	EventPromptNumber int64
	At                time.Time
	StartedAt         time.Time
}

// RecordsResult reports whether this update closes a prompt with a terminal result.
func (u TurnUpdate) RecordsResult() bool {
	return u.Event == execution.TurnFinished || u.Event == execution.SteeringFailed
}

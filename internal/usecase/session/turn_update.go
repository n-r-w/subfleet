package session

import (
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TurnUpdate commits one ordered event, the resulting view, and any terminal result together.
type TurnUpdate struct {
	FailedAssignment  mo.Option[string]
	View              state.View
	Event             state.EventKind
	BackendID         string
	Prompt            string
	WithContext       bool // WithContext marks accepted input that carried workflow guidance.
	Progress          state.Progress
	Workflow          mo.Option[workflow.Event]
	Detail            error
	SubmissionFailure mo.Option[state.FailureError]
	Binding           PreparedLaunch
	DriverState       DriverState
	PaneScreen        string
	PromptNumber      int64
	EventPromptNumber int64
	At                time.Time
	StartedAt         time.Time
}

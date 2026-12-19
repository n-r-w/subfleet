package workflow

import (
	"errors"

	"github.com/samber/mo"
)

// Workflow operation reasons complement the domain's move and exit refusals.
var (
	ErrWorkflowsUnavailable = errors.New("workflows unavailable")
	ErrWorkflowAccess       = errors.New("session verification failed")
	ErrWorkflowDirectory    = errors.New("workflow directory resolution failed")
	ErrWorkflowRead         = errors.New("workflow read failed")
	ErrWorkflowStart        = errors.New("workflow activation failed")
	ErrWorkflowSave         = errors.New("workflow save failed")
	ErrRunUnavailable       = errors.New("run unavailable")
	ErrWorkflowForbidden    = errors.New("workflow not permitted")
	ErrRevisionChanged      = errors.New("selected revision no longer active")
	ErrActiveRun            = errors.New("already has an active run")
	ErrSameWorkflow         = errors.New("replacement matches current workflow")
)

// OperationError carries a refusal or failure reason, any runtime cause and authorized state.
type OperationError struct {
	// Reason is the workflow sentinel error classifying the refusal or failure.
	Reason error
	// Cause preserves the underlying runtime error when present.
	Cause error
	// Current holds the authorized run snapshot available when the error occurred.
	Current mo.Option[Run]
}

// Error keeps the original operator diagnostic.
func (e OperationError) Error() string {
	if e.Cause != nil {
		return e.Cause.Error()
	}
	if e.Reason != nil {
		return e.Reason.Error()
	}
	return "workflow operation failed"
}

// Unwrap preserves both the runtime cause and the refusal reason for error matching.
func (e OperationError) Unwrap() []error {
	switch {
	case e.Cause != nil && e.Reason != nil:
		return []error{e.Cause, e.Reason}
	case e.Cause != nil:
		return []error{e.Cause}
	case e.Reason != nil:
		return []error{e.Reason}
	default:
		return nil
	}
}

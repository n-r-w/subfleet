package mcp

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Workflow operation reasons complement the domain's move and exit refusals.
var (
	ErrWorkflowAccess    = errors.New("session verification failed")
	ErrWorkflowDirectory = errors.New("workflow directory resolution failed")
	ErrWorkflowRead      = errors.New("workflow read failed")
	ErrWorkflowStart     = errors.New("workflow activation failed")
	ErrWorkflowSave      = errors.New("workflow save failed")
	ErrRunUnavailable    = errors.New("run unavailable")
	ErrWorkflowForbidden = errors.New("workflow not permitted")
	ErrRevisionChanged   = errors.New("selected revision no longer active")
	ErrActiveRun         = errors.New("session already has an active run")
	ErrStartKeyConflict  = errors.New("start key reused with different arguments")
	ErrSameWorkflow      = errors.New("replacement matches current workflow")
)

// WorkflowError carries a refusal or failure reason, any runtime cause and authorized state.
type WorkflowError struct {
	Reason  error
	Cause   error
	Current mo.Option[workflow.Run]
}

// Error keeps the original operator diagnostic.
func (e WorkflowError) Error() string {
	if err := e.Unwrap(); err != nil {
		return err.Error()
	}
	return callFailed
}

// Unwrap preserves the runtime cause or the original refusal.
func (e WorkflowError) Unwrap() error {
	if e.Cause != nil {
		return e.Cause
	}
	return e.Reason
}

// agentAdvice selects the correction from the decision alone, never the runtime cause.
func (e WorkflowError) agentAdvice() string {
	const (
		accessFailure = "Could not verify session access."
		readFailure   = "Could not read the workflow."
		writeFailure  = "Could not save the change. Use workflow_inspect before retrying."
		startFailure  = "Could not confirm activation. If you retry, use the same start_key and arguments."
		badDirectory  = "Use an accessible absolute directory as cwd."
		unavailable   = "Run unavailable. Choose a run from workflow_find."
		forbidden     = "Choose a permitted workflow from workflow_list."
		changed       = "the revision is no longer active"
		busy          = "This session already has an active run. " +
			"Use workflow_find and workflow_inspect before replacing it."
		conflict = "Conflicting start_key. For a retry, use the original arguments. " +
			"Use a new key only for a new task."
		same            = "cannot replace a run with the same workflow"
		basisRequired   = "basis must not be blank"
		unavailableMove = "only transitions listed for the current stage are available"
		requiredChoice  = "supply one ground ID for this transition"
		noGrounds       = "omit ground for a transition with no grounds"
		badGround       = "use a ground ID listed for this transition"
		reasonRequired  = "reason must not be blank"
	)
	advice := []struct {
		reason  error
		message string
	}{
		{ErrWorkflowAccess, accessFailure},
		{ErrWorkflowDirectory, badDirectory},
		{ErrWorkflowRead, readFailure},
		{ErrWorkflowStart, startFailure},
		{ErrWorkflowSave, writeFailure},
		{ErrRunUnavailable, unavailable},
		{ErrWorkflowForbidden, forbidden},
		{ErrRevisionChanged, changed},
		{ErrActiveRun, busy},
		{ErrStartKeyConflict, conflict},
		{ErrSameWorkflow, same},
		{workflow.ErrBlankBasis, basisRequired},
		{workflow.ErrUnavailableMove, unavailableMove},
		{workflow.ErrMissingGround, requiredChoice},
		{workflow.ErrUnexpectedGround, noGrounds},
		{workflow.ErrUnknownGround, badGround},
		{workflow.ErrBlankReason, reasonRequired},
	}
	for _, entry := range advice {
		if errors.Is(e.Reason, entry.reason) {
			return entry.message
		}
	}
	return callFailed
}

// message provides the actual stage and choices only for an authorized refusal.
func (e WorkflowError) message() string {
	// Mask the advice before adding the workflow author's stage content.
	advice := session.MaskBearers(e.agentAdvice())
	run, ok := e.Current.Get()
	if !ok {
		return advice
	}
	if run.Status != workflow.Active {
		const closed = "Change refused: %s. Run %s is %s at revision %d."
		text := fmt.Sprintf(closed, advice, run.ID, run.Status, run.Revision)
		if next, exists := run.Successor.Get(); exists {
			const successor = "%s Use workflow_inspect with successor run_id=%s."
			return fmt.Sprintf(successor, text, next)
		}
		return text
	}
	const current = "Change refused: %s. Current revision %d, stage: %s"
	// Only validated strings, arrays and booleans are serialized.
	data, _ := json.Marshal(stageResult(run, false))
	return fmt.Sprintf(current, advice, run.Revision, data)
}

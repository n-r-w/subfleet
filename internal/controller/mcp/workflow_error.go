package mcp

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// workflowAgentAdvice selects the correction from the decision alone, never the runtime cause.
func workflowAgentAdvice(err workflow.OperationError) string {
	const (
		accessFailure = "Could not verify session access."
		readFailure   = "Could not read the workflow."
		writeFailure  = "Could not confirm the change. Use workflow_inspect on the original run before retrying."
		startFailure  = "Could not confirm activation. Check workflow_find before starting again."
		badDirectory  = "Use an accessible absolute directory as cwd."
		unavailable   = "Run unavailable. Choose a run from workflow_find."
		forbidden     = "Choose a permitted workflow from your available workflows."
		changed       = "the revision is no longer active"
		busy          = "An active workflow run already exists. " +
			"Use workflow_find and workflow_inspect before replacing or exiting it."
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
		{workflow.ErrWorkflowAccess, accessFailure},
		{workflow.ErrWorkflowDirectory, badDirectory},
		{workflow.ErrWorkflowRead, readFailure},
		{workflow.ErrWorkflowStart, startFailure},
		{workflow.ErrWorkflowSave, writeFailure},
		{workflow.ErrRunUnavailable, unavailable},
		{workflow.ErrWorkflowForbidden, forbidden},
		{workflow.ErrRevisionChanged, changed},
		{workflow.ErrActiveRun, busy},
		{workflow.ErrSameWorkflow, same},
		{workflow.ErrBlankBasis, basisRequired},
		{workflow.ErrUnavailableMove, unavailableMove},
		{workflow.ErrMissingGround, requiredChoice},
		{workflow.ErrUnexpectedGround, noGrounds},
		{workflow.ErrUnknownGround, badGround},
		{workflow.ErrBlankReason, reasonRequired},
	}
	for _, entry := range advice {
		if errors.Is(err.Reason, entry.reason) {
			return entry.message
		}
	}
	return callFailed
}

// workflowErrorMessage provides the actual stage and choices only for an authorized refusal.
func workflowErrorMessage(err workflow.OperationError) string {
	advice := workflowAgentAdvice(err)
	run, ok := err.Current.Get()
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
	data, _ := json.Marshal(stageResult(run.ActiveStageProjection(false)))
	return fmt.Sprintf(current, advice, run.Revision, data)
}

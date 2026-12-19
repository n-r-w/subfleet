package viewdata

import (
	"time"

	"github.com/samber/mo"
)

// WorkflowRunStatus classifies the lifecycle state of a workflow run.
type WorkflowRunStatus string

// Workflow run status values match the Operator workflow lifecycle labels.
const (
	WorkflowRunActive   WorkflowRunStatus = "active"
	WorkflowRunExited   WorkflowRunStatus = "exited"
	WorkflowRunReplaced WorkflowRunStatus = "replaced"
	WorkflowRunFailed   WorkflowRunStatus = "failed"
)

// WorkflowEventKind classifies one recorded workflow lifecycle mutation.
type WorkflowEventKind string

// Workflow event kind values match the Operator workflow history labels.
const (
	WorkflowInitial    WorkflowEventKind = "initial_workflow"
	WorkflowActivate   WorkflowEventKind = "activate"
	WorkflowTransition WorkflowEventKind = "transition"
	WorkflowReplace    WorkflowEventKind = "replace"
	WorkflowExit       WorkflowEventKind = "exit"
)

// WorkflowStage pairs a stage identifier with its optional human-readable summary.
type WorkflowStage struct {
	// ID is the stage identifier within its workflow.
	ID string
	// Summary is the optional stage description or goal.
	Summary string
}

// WorkflowEvent describes one recorded workflow lifecycle change.
type WorkflowEvent struct {
	// RunID identifies the workflow run that recorded this event.
	RunID string
	// WorkflowID identifies the workflow active at this event.
	WorkflowID string
	// Revision is the monotonic revision number of the run after this event.
	Revision int64
	// Kind classifies the lifecycle mutation.
	Kind WorkflowEventKind
	// From holds the source stage for transitions, replacements, or exits.
	From mo.Option[WorkflowStage]
	// To holds the destination stage for initial, activate, or transition events.
	To mo.Option[WorkflowStage]
	// Ground holds the optional transition ground or rule basis.
	Ground mo.Option[string]
	// Basis holds the optional evidence explaining the transition.
	Basis mo.Option[string]
	// Reason holds the optional rationale for an exit or replacement.
	Reason mo.Option[string]
	// SuccessorID holds the replacement run ID when Kind is WorkflowReplace.
	SuccessorID mo.Option[string]
	// SuccessorWorkflowID holds the replacement workflow ID when Kind is WorkflowReplace.
	SuccessorWorkflowID mo.Option[string]
	// SuccessorStage holds the initial stage of the replacement workflow, if any.
	SuccessorStage mo.Option[WorkflowStage]
	// CreatedAt is when the event was recorded.
	CreatedAt time.Time
}

// WorkflowRun summarizes one scoped workflow run and its recorded transition chronology.
type WorkflowRun struct {
	// RunID is the unique identifier of the workflow run.
	RunID string
	// WorkflowID identifies the workflow definition.
	WorkflowID string
	// StageID is the run's current or final stage identifier.
	StageID string
	// StageSummary holds the optional human-readable summary of StageID.
	StageSummary mo.Option[string]
	// Status is the current lifecycle state of the run.
	Status WorkflowRunStatus
	// Revision is the latest revision number of the run.
	Revision int64
	// Initiator is the caller role that owns the run.
	Initiator string
	// Agent holds the delegated subagent role name, if any.
	Agent mo.Option[string]
	// OrchestratorID holds the owning orchestrator label, if any.
	OrchestratorID mo.Option[string]
	// SessionID holds the linked session identifier for delegated runs.
	SessionID mo.Option[string]
	// SuccessorID holds the replacement run identifier when Status is WorkflowRunReplaced.
	SuccessorID mo.Option[string]
	// Description holds the optional task description associated with the run.
	Description mo.Option[string]
	// CWD is the logical working directory for the run.
	CWD string
	// PhysicalCWD is the resolved canonical working directory path.
	PhysicalCWD string
	// GitCommonDir holds the shared Git directory path when inside a repository.
	GitCommonDir mo.Option[string]
	// Events holds the chronological transition history for the run.
	Events []WorkflowEvent
	// CreatedAt is when the run was created.
	CreatedAt time.Time
	// UpdatedAt is when the run was last updated.
	UpdatedAt time.Time
}

// WorkflowError describes one recent workflow operation failure visible in the errors pane.
type WorkflowError struct {
	// OccurredAt is when the failure occurred.
	OccurredAt time.Time
	// Operation names the workflow operation that failed.
	Operation string
	// Message carries the full diagnostic error text.
	Message string
	// Initiator holds the caller role associated with the failed operation, if any.
	Initiator mo.Option[string]
	// PhysicalCWD holds the resolved working directory associated with the failure, if any.
	PhysicalCWD mo.Option[string]
	// RunID holds the related workflow run identifier, if any.
	RunID mo.Option[string]
	// SessionID holds the related session identifier, if any.
	SessionID mo.Option[string]
}

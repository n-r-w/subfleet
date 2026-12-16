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
	ID      string
	Summary string
}

// WorkflowEvent describes one recorded workflow lifecycle change.
type WorkflowEvent struct {
	RunID               string
	WorkflowID          string
	Revision            int64
	Kind                WorkflowEventKind
	From                mo.Option[WorkflowStage]
	To                  mo.Option[WorkflowStage]
	Ground              mo.Option[string]
	Basis               mo.Option[string]
	Reason              mo.Option[string]
	SuccessorID         mo.Option[string]
	SuccessorWorkflowID mo.Option[string]
	SuccessorStage      mo.Option[WorkflowStage]
	CreatedAt           time.Time
}

// WorkflowRun summarizes one scoped workflow run and its recorded transition chronology.
type WorkflowRun struct {
	RunID          string
	WorkflowID     string
	StageID        string
	StageSummary   mo.Option[string]
	Status         WorkflowRunStatus
	Revision       int64
	Initiator      string
	Agent          mo.Option[string]
	OrchestratorID mo.Option[string]
	SessionID      mo.Option[string]
	SuccessorID    mo.Option[string]
	Description    mo.Option[string]
	CWD            string
	PhysicalCWD    string
	GitCommonDir   mo.Option[string]
	Events         []WorkflowEvent
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// WorkflowError describes one recent workflow operation failure visible in the errors pane.
type WorkflowError struct {
	OccurredAt  time.Time
	Operation   string
	Message     string
	Initiator   mo.Option[string]
	PhysicalCWD mo.Option[string]
	RunID       mo.Option[string]
	SessionID   mo.Option[string]
}

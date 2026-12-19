package watch

import (
	"time"

	"github.com/samber/mo"
)

// SessionStatus classifies the runtime state of an Operator session snapshot.
type SessionStatus string

// Operator session lifecycle status values.
const (
	SessionStarting  SessionStatus = "starting"
	SessionRunning   SessionStatus = "running"
	SessionIdle      SessionStatus = "idle"
	SessionError     SessionStatus = "error"
	SessionSuspended SessionStatus = "suspended"
)

// Failure carries a structured failure diagnostic from an Operator snapshot.
type Failure struct {
	Code           string          // Machine-readable failure classification code.
	Message        string          // Human-readable failure diagnostic message.
	Uncertain      bool            // Reports whether execution outcome could not be confirmed.
	MayHaveEffects mo.Option[bool] // Indicates whether the failed operation may have produced side effects.
}

// Session holds one Operator session summary snapshot.
type Session struct {
	ID             string             // Operator session identifier.
	OrchestratorID string             // Identifier of the orchestrating session that owns this session.
	LocalSessionID string             // Backend-local session identifier.
	Initiator      string             // Identity that initiated the session.
	Agent          string             // Configured subagent role name.
	Backend        string             // Backend runtime identifier.
	BackendAgent   mo.Option[string]  // Optional backend-specific agent name.
	Model          mo.Option[string]  // Optional model override used by the session.
	Thinking       mo.Option[string]  // Optional thinking/reasoning level override.
	Description    string             // Short task description for the session.
	CWD            string             // Requested working directory path.
	PhysicalCWD    string             // Resolved canonical working directory path.
	Status         SessionStatus      // Current lifecycle status of the session.
	Failure        mo.Option[Failure] // Terminal or active session failure diagnostic, if any.
	WriteFault     mo.Option[Failure] // Latest persistence write fault affecting the session, if any.
	LastEventSeq   int64              // Sequence number of the last committed journal event.
	CreatedAt      time.Time          // Timestamp when the session was created.
	UpdatedAt      time.Time          // Timestamp of the latest session state update.
}

// WorkflowRunStatus classifies the lifecycle state of an Operator workflow run snapshot.
type WorkflowRunStatus string

// Operator workflow run status values.
const (
	WorkflowRunActive   WorkflowRunStatus = "active"
	WorkflowRunExited   WorkflowRunStatus = "exited"
	WorkflowRunReplaced WorkflowRunStatus = "replaced"
	WorkflowRunFailed   WorkflowRunStatus = "failed"
)

// WorkflowEventKind classifies one Operator workflow lifecycle event.
type WorkflowEventKind string

// Operator workflow event kind values.
const (
	WorkflowInitial    WorkflowEventKind = "initial_workflow"
	WorkflowActivate   WorkflowEventKind = "activate"
	WorkflowTransition WorkflowEventKind = "transition"
	WorkflowReplace    WorkflowEventKind = "replace"
	WorkflowExit       WorkflowEventKind = "exit"
)

// WorkflowStage pairs a stage identifier with its human-readable summary.
type WorkflowStage struct {
	ID      string // Stable workflow stage identifier.
	Summary string // Human-readable summary of the stage.
}

// WorkflowEvent carries one recorded workflow lifecycle event from the Operator API.
type WorkflowEvent struct {
	RunID               string                   // Identifier of the workflow run that emitted this event.
	WorkflowID          string                   // Identifier of the workflow definition for the run.
	Revision            int64                    // Monotonic event revision within the workflow run.
	Kind                WorkflowEventKind        // Lifecycle transition kind represented by this event.
	From                mo.Option[WorkflowStage] // Previous stage before the event, when applicable.
	To                  mo.Option[WorkflowStage] // Destination stage after the event, when applicable.
	Ground              mo.Option[string]        // Optional recorded basis category for a transition.
	Basis               mo.Option[string]        // Optional evidence summary justifying a transition.
	Reason              mo.Option[string]        // Optional exit or lifecycle rationale.
	SuccessorID         mo.Option[string]        // Identifier of the replacement run on replace events.
	SuccessorWorkflowID mo.Option[string]        // Workflow definition identifier of the replacement run.
	SuccessorStage      mo.Option[WorkflowStage] // Initial stage of the replacement run.
	CreatedAt           time.Time                // Timestamp when the workflow event was recorded.
}

// WorkflowRun holds one Operator workflow run summary snapshot.
type WorkflowRun struct {
	RunID          string            // Unique workflow run identifier.
	WorkflowID     string            // Workflow definition identifier.
	StageID        string            // Identifier of the current or final stage.
	StageSummary   mo.Option[string] // Optional summary of the current stage.
	Status         WorkflowRunStatus // Current lifecycle status of the workflow run.
	Revision       int64             // Latest recorded revision number for the run.
	Initiator      string            // Identity that initiated the workflow run.
	Agent          mo.Option[string] // Optional subagent role associated with the run.
	OrchestratorID mo.Option[string] // Optional owning orchestrator session identifier.
	SessionID      mo.Option[string] // Optional associated session identifier.
	SuccessorID    mo.Option[string] // Replacement run identifier when replaced.
	Description    mo.Option[string] // Optional human-readable description of the run.
	CWD            string            // Requested working directory for the run.
	PhysicalCWD    string            // Resolved canonical working directory for the run.
	GitCommonDir   mo.Option[string] // Optional Git common directory for repository scoping.
	Events         []WorkflowEvent   // Recorded lifecycle events for the run.
	CreatedAt      time.Time         // Timestamp when the run was created.
	UpdatedAt      time.Time         // Timestamp of the latest run update.
}

// WorkflowError holds one Operator recent workflow error snapshot.
type WorkflowError struct {
	OccurredAt  time.Time         // Timestamp when the error occurred.
	Operation   string            // Workflow operation that failed.
	Message     string            // Original error diagnostic message.
	Initiator   mo.Option[string] // Optional identity that triggered the operation.
	PhysicalCWD mo.Option[string] // Optional canonical working directory for the operation.
	RunID       mo.Option[string] // Optional workflow run identifier associated with the error.
	SessionID   mo.Option[string] // Optional session identifier associated with the error.
}

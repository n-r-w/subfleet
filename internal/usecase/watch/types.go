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

// Failure carries a structured failure diagnostic from an Operator snapshot or history event.
type Failure struct {
	Code           string
	Message        string
	Uncertain      bool
	MayHaveEffects mo.Option[bool]
}

// AttachHint identifies a live tmux target associated with a session.
type AttachHint struct {
	PaneID     string
	SocketPath string
}

// Session holds one Operator session summary snapshot.
type Session struct {
	ID             string
	OrchestratorID string
	LocalSessionID string
	Initiator      string
	Agent          string
	Backend        string
	BackendAgent   mo.Option[string]
	Model          mo.Option[string]
	Thinking       mo.Option[string]
	Description    string
	CWD            string
	PhysicalCWD    string
	Status         SessionStatus
	Failure        mo.Option[Failure]
	WriteFault     mo.Option[Failure]
	AttachHint     mo.Option[AttachHint]
	LastEventSeq   int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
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
	ID      string
	Summary string
}

// WorkflowEvent carries one recorded workflow lifecycle event from the Operator API.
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

// WorkflowRun holds one Operator workflow run summary snapshot.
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

// WorkflowError holds one Operator recent workflow error snapshot.
type WorkflowError struct {
	OccurredAt  time.Time
	Operation   string
	Message     string
	Initiator   mo.Option[string]
	PhysicalCWD mo.Option[string]
	RunID       mo.Option[string]
	SessionID   mo.Option[string]
}

// HistoryEventKind classifies one committed Operator session history record.
type HistoryEventKind string

// Operator history event kind values.
const (
	EventBackendSessionBound   HistoryEventKind = "backend_session_bound"
	EventCheckpointSaved       HistoryEventKind = "checkpoint_saved"
	EventInputQueued           HistoryEventKind = "input_queued"
	EventInputSent             HistoryEventKind = "input_sent"
	EventInterruptIntent       HistoryEventKind = "interrupt_intent"
	EventLaunchBound           HistoryEventKind = "launch_bound"
	EventObservationLost       HistoryEventKind = "observation_lost"
	EventOutput                HistoryEventKind = "output"
	EventProcessExit           HistoryEventKind = "process_exit"
	EventRuntimeBound          HistoryEventKind = "runtime_bound"
	EventRuntimeCleanupBlocked HistoryEventKind = "runtime_cleanup_blocked"
	EventRuntimeReleaseFailed  HistoryEventKind = "runtime_release_failed"
	EventRuntimeReleased       HistoryEventKind = "runtime_released"
	EventSessionCreated        HistoryEventKind = "session_created"
	EventSessionSuspended      HistoryEventKind = "session_suspended"
	EventSteeringFailed        HistoryEventKind = "steering_failed"
	EventSubmissionFailed      HistoryEventKind = "submission_failed"
	EventTurnAccepted          HistoryEventKind = "turn_accepted"
	EventTurnFinished          HistoryEventKind = "turn_finished"
	EventTurnSteered           HistoryEventKind = "turn_steered"
	EventWorkflow              HistoryEventKind = "workflow"
)

// HistoryOutputKind classifies the content of an output history event.
type HistoryOutputKind string

// Operator history output kind values.
const (
	OutputDiagnostic HistoryOutputKind = "diagnostic"
	OutputText       HistoryOutputKind = "text"
	OutputThinking   HistoryOutputKind = "thinking"
	OutputToolCall   HistoryOutputKind = "tool_call"
	OutputToolResult HistoryOutputKind = "tool_result"
)

// HistoryOutcome classifies the settled outcome of a turn in history.
type HistoryOutcome string

// Operator history turn outcome values.
const (
	OutcomeCompleted HistoryOutcome = "completed"
	OutcomeFailed    HistoryOutcome = "failed"
	OutcomeStopped   HistoryOutcome = "stopped"
)

// HistoryPayload holds untagged event-specific facts for one history event.
type HistoryPayload struct {
	Args     map[string]any
	Detail   mo.Option[string]
	Failure  mo.Option[Failure]
	IsError  mo.Option[bool]
	Kind     mo.Option[HistoryOutputKind]
	Outcome  mo.Option[HistoryOutcome]
	Prompt   mo.Option[string]
	Response mo.Option[string]
	Subject  mo.Option[string]
	Text     mo.Option[string]
	Tool     mo.Option[string]
	ToolID   mo.Option[string]
	Workflow mo.Option[WorkflowEvent]
}

// HistoryEvent holds one committed record from a session's Operator event stream.
type HistoryEvent struct {
	CreatedAt    time.Time
	Kind         HistoryEventKind
	Payload      HistoryPayload
	PromptNumber int64
	Seq          int64
	SessionID    string
}

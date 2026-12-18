// Package transcript projects durable session history events into consumer-neutral semantic entries.
package transcript

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// EntryKind selects the explicit semantic category of a projected transcript entry.
type EntryKind string

// Semantic entry kinds projected from session history events.
const (
	Prompt              EntryKind = "prompt"               // Prompt holds a turn prompt or canceled queued prompt.
	Answer              EntryKind = "answer"               // Answer holds assistant Markdown output.
	Thinking            EntryKind = "thinking"             // Thinking holds assistant reasoning output.
	Tool                EntryKind = "tool"                 // Tool holds a tool call and its correlated result.
	Subagent            EntryKind = "subagent"             // Subagent holds a structured init or subagent_* MCP call.
	Workflow            EntryKind = "workflow"             // Workflow holds a server-recorded workflow lifecycle event.
	Diagnostic          EntryKind = "diagnostic"           // Diagnostic holds a backend diagnostic output record.
	SessionStarted      EntryKind = "session_started"      // SessionStarted marks initial session creation.
	SessionSuspended    EntryKind = "session_suspended"    // SessionSuspended marks conversation handle release.
	TurnFailed          EntryKind = "turn_failed"          // TurnFailed records a failed turn settlement.
	TurnFinishedOther   EntryKind = "turn_finished_other"  // TurnFinishedOther records a non-standard turn outcome.
	InterruptDiagnostic EntryKind = "interrupt_diagnostic" // InterruptDiagnostic preserves an interrupt failure detail.
	LifecycleFailure    EntryKind = "lifecycle_failure"    // LifecycleFailure records a session or runtime failure.
	UnknownEvent        EntryKind = "unknown_event"        // UnknownEvent preserves an unrecognized history event kind.
)

// EntryStatus captures the semantic severity or actor role of a projected entry without palette dependencies.
type EntryStatus string

// Semantic entry statuses shared across transcript consumers.
const (
	StatusNeutral   EntryStatus = "neutral"   // StatusNeutral marks neutral metadata or lifecycle notes.
	StatusInfo      EntryStatus = "info"      // StatusInfo marks active prompts, pending calls, or workflow updates.
	StatusAssistant EntryStatus = "assistant" // StatusAssistant marks assistant output.
	StatusSuccess   EntryStatus = "success"   // StatusSuccess marks completed calls or workflow exits.
	StatusWarning   EntryStatus = "warning"   // StatusWarning marks canceled/non-standard settlements or wait timeouts.
	StatusFailure   EntryStatus = "failure"   // StatusFailure marks failed calls, turns, or diagnostic errors.
)

// ToolState tracks the execution lifecycle of a projected generic tool entry.
type ToolState string

// Generic tool call lifecycle states.
const (
	ToolPending   ToolState = "pending"   // ToolPending marks a tool call without a recorded result yet.
	ToolSucceeded ToolState = "succeeded" // ToolSucceeded marks a completed tool call.
	ToolFailed    ToolState = "failed"    // ToolFailed marks a failed tool call.
)

// Prompt settlement annotations attached when a turn is stopped.
const (
	SettlementInterrupted = "interrupted"           // SettlementInterrupted marks an accepted turn stopped mid-flight.
	SettlementCanceled    = "canceled before start" // SettlementCanceled marks a queued turn stopped before start.
)

// ToolArgument holds one formatted tool argument key and its full string value.
type ToolArgument struct {
	Key   string
	Value string
}

// SubagentOp identifies a Subfleet init or subagent_* MCP tool operation.
type SubagentOp string

// Subagent MCP tool operation names.
const (
	SubagentOpInit   SubagentOp = "init"
	SubagentOpList   SubagentOp = "subagent_list"
	SubagentOpStart  SubagentOp = "subagent_start"
	SubagentOpSend   SubagentOp = "subagent_send"
	SubagentOpWait   SubagentOp = "subagent_wait"
	SubagentOpStatus SubagentOp = "subagent_status"
	SubagentOpStop   SubagentOp = "subagent_stop"
)

// SubagentCallState tracks whether a subagent MCP tool call is still running, succeeded, or failed.
type SubagentCallState string

// Subagent call lifecycle states.
const (
	SubagentPending   SubagentCallState = "pending"
	SubagentSucceeded SubagentCallState = "succeeded"
	SubagentFailed    SubagentCallState = "failed"
)

// SubagentListItem holds one role entry returned by subagent_list or init.
type SubagentListItem struct {
	Name        string
	Description string
}

// SubagentWorkflowItem holds one workflow entry returned by init.
type SubagentWorkflowItem struct {
	ID          string
	Description string
}

// SubagentWaitResult holds one settled session entry returned by subagent_wait.
type SubagentWaitResult struct {
	ID       string
	Outcome  string
	Response mo.Option[string]
}

// SubagentStatusSession holds one session entry returned by subagent_status.
type SubagentStatusSession struct {
	ID          string
	Subagent    string
	Description string
	Status      string
	Outcome     string
}

// SubagentCall stores structured arguments and results for one subagent_* or init MCP tool call.
type SubagentCall struct {
	Op    SubagentOp
	State SubagentCallState

	TargetRole      string
	TargetSessionID string
	SessionIDs      []string
	CWD             string
	Description     string
	Prompt          string
	Message         string
	Mode            string
	TimeoutSeconds  mo.Option[float64]

	RawResult          string
	ErrorText          string
	ListParsed         bool
	StartedID          string
	WaitParsed         bool
	WaitTimeout        bool
	StatusParsed       bool
	StopOutcome        string
	WaitResults        []SubagentWaitResult
	Sessions           []SubagentStatusSession
	InitSubagents      []SubagentListItem
	ListItems          []SubagentListItem
	AvailableWorkflows []SubagentWorkflowItem
}

// Entry represents one projected semantic transcript item with stable index and consumer-neutral fields.
type Entry struct {
	Index      int
	Kind       EntryKind
	Hidden     bool
	TurnNumber int64
	CreatedAt  time.Time
	Settlement string
	EventKind  execution.EventKind
	Outcome    execution.Outcome
	ToolName   string
	ToolState  ToolState
	Text       string
	Detail     string
	Result     string
	ToolArgs   []ToolArgument
	Workflow   mo.Option[workflow.Event]
	Subagent   mo.Option[SubagentCall]
	Status     EntryStatus
}

// PatchOp identifies whether a transcript patch appends a new entry or updates an existing one in place.
type PatchOp string

// Incremental transcript patch operations.
const (
	PatchAppend PatchOp = "append" // PatchAppend appends Entry at Entry.Index == len(entries).
	PatchUpdate PatchOp = "update" // PatchUpdate replaces the existing entry at Entry.Index.
)

// Patch carries one incremental mutation produced by Projector.Apply.
type Patch struct {
	Op    PatchOp
	Entry Entry
}

// ApplyResult holds the ordered patches and subagent role change indicator emitted by one Apply call.
type ApplyResult struct {
	Patches      []Patch
	RolesChanged bool
}

// Package transcript projects durable session history events into consumer-neutral semantic entries.
package transcript

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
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
	Workflow            EntryKind = "workflow"             // Workflow holds a lifecycle or read event.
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
	StatusWarning   EntryStatus = "warning"   // StatusWarning marks canceled or non-standard settlements.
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
	Key   string // Key is the normalized argument field name.
	Value string // Value is the formatted argument string (with empty strings quoted as "").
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
	Name        string // Name is the subagent role identifier.
	Description string // Description summarizes the role's purpose.
}

// SubagentWorkflowItem holds one workflow entry returned by init.
type SubagentWorkflowItem struct {
	ID          string // ID is the workflow identifier.
	Description string // Description summarizes the workflow's purpose.
}

// SubagentWaitResult holds one settled session entry returned by subagent_wait.
type SubagentWaitResult struct {
	ID        string            // ID is the waited child session identifier.
	Outcome   string            // Outcome is the session's reported turn outcome.
	StoppedBy mo.Option[string] // Stop attribution when supplied by the wait.
	Response  mo.Option[string] // Response holds the returned final text when present.
}

// SubagentStatusSession holds one session entry returned by subagent_status.
type SubagentStatusSession struct {
	ID          string // ID is the child session identifier.
	Subagent    string // Subagent is the role name of the session.
	Description string // Description is the session's task description.
	Status      string // Status is the current lifecycle state.
	Outcome     string // Outcome is the latest turn outcome, if settled.
}

// SubagentCall stores structured arguments and results for one subagent_* or init MCP tool call.
type SubagentCall struct {
	Op    SubagentOp        // Op identifies which Subfleet MCP tool was called.
	State SubagentCallState // State tracks whether the call is pending, succeeded, or failed.

	TargetRole      string             // TargetRole is the requested subagent role name.
	TargetSessionID string             // TargetSessionID is the single target child session ID.
	SessionIDs      []string           // SessionIDs lists target session IDs for multi-session waits.
	CWD             string             // CWD is the working directory supplied for subagent_start.
	Description     string             // Description is the task summary supplied for subagent_start.
	Prompt          string             // Prompt is the initial prompt text sent to a new subagent.
	Message         string             // Message is the follow-up message sent via subagent_send.
	TimeoutSeconds  mo.Option[float64] // TimeoutSeconds is the requested wait timeout in seconds.

	RawResult              string                  // RawResult preserves unparsed result text (omitted for init).
	ErrorText              string                  // ErrorText holds the unwrapped error text when State is failed.
	ListParsed             bool                    // ListParsed reports whether a subagent_list payload was parsed.
	StartedID              string                  // StartedID is the child session ID returned by subagent_start.
	WaitParsed             bool                    // WaitParsed reports whether a subagent_wait payload was parsed.
	WaitTimeout            bool                    // WaitTimeout reports whether subagent_wait returned due to timeout.
	StatusParsed           bool                    // StatusParsed reports whether a subagent_status payload was parsed.
	StopOutcome            string                  // StopOutcome is the outcome string returned by subagent_stop.
	WaitResults            []SubagentWaitResult    // WaitResults holds parsed results from subagent_wait.
	WaitInactiveSessionIDs []string                // Caller-local IDs with no running task or unread result.
	Sessions               []SubagentStatusSession // Sessions holds parsed session rows from subagent_status.
	InitSubagents          []SubagentListItem      // InitSubagents holds available roles returned by init.
	ListItems              []SubagentListItem      // ListItems holds available roles returned by subagent_list.
	AvailableWorkflows     []SubagentWorkflowItem  // AvailableWorkflows holds available workflows returned by init.
}

// Entry represents one projected semantic transcript item with stable index and consumer-neutral fields.
type Entry struct {
	Index          int                                 // Index is the stable zero-based transcript position.
	Kind           EntryKind                           // Kind identifies the semantic category of this entry.
	Hidden         bool                                // Hidden hides redundant tool rows suppressed by a workflow card.
	TurnNumber     int64                               // Containing prompt number.
	CreatedAt      time.Time                           // CreatedAt is the timestamp of the originating history event.
	CompletedAt    mo.Option[time.Time]                // CompletedAt is the result time when the tool call start is known.
	Settlement     string                              // Settlement annotates stopped prompts (interrupted or canceled).
	EventKind      execution.EventKind                 // EventKind preserves the originating history event kind.
	Outcome        execution.Outcome                   // Outcome records the turn outcome on TurnFinished entries.
	ToolName       string                              // ToolName is the tool's unqualified display name.
	ToolServer     string                              // ToolServer is the canonical MCP server when known.
	ToolState      ToolState                           // ToolState describes the generic tool lifecycle.
	ToolBackground bool                                // ToolBackground marks an invocation that moved to the background.
	Text           string                              // Text holds primary prompt, answer, thinking, or diagnostic text.
	Detail         string                              // Detail holds secondary summary or failure diagnostic text.
	Result         string                              // Result holds the body of a generic tool result when not promoted.
	Subject        string                              // Subject is the original subject distinct from argument summary.
	SoleResult     bool                                // SoleResult marks output promoted to Detail for preview.
	ToolArgs       []ToolArgument                      // ToolArgs holds formatted arguments for generic tool calls.
	Workflow       mo.Option[workflow.Event]           // Workflow holds the structured lifecycle event.
	WorkflowCall   mo.Option[subfleetmcp.WorkflowCall] // Read-only workflow invocation.
	Subagent       mo.Option[SubagentCall]             // Subagent holds the structured payload for Subagent entries.
	Status         EntryStatus                         // Status conveys consumer-neutral severity or actor role.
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
	Op    PatchOp // Op selects append or in-place update.
	Entry Entry   // Entry holds the new or updated entry snapshot.
}

// ApplyResult holds the ordered patches and subagent role change indicator emitted by one Apply call.
type ApplyResult struct {
	Patches      []Patch // Patches lists incremental transcript mutations in application order.
	RolesChanged bool    // RolesChanged reports whether learned subagentRoles mappings changed.
}

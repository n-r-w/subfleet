package viewdata

import "github.com/samber/mo"

// EntryKind selects the semantic category of a projected history entry.
type EntryKind uint8

// Entry kinds distinguish transcript rows by semantic category.
const (
	PlainEntry    EntryKind = iota // PlainEntry holds a heading and optional diagnostic text.
	PromptEntry                    // PromptEntry holds an authored Markdown prompt.
	AnswerEntry                    // AnswerEntry holds an assistant Markdown answer.
	ToolEntry                      // ToolEntry holds a tool call and its correlated result.
	WorkflowEntry                  // WorkflowEntry holds a server-recorded workflow lifecycle event.
	SubagentEntry                  // SubagentEntry holds a structured subagent_* or init MCP tool call.
)

// EntryStatus captures the semantic severity or role of a history entry without palette dependencies.
type EntryStatus uint8

// Entry statuses classify semantic severity or actor role independently of palette tones.
const (
	StatusNeutral   EntryStatus = iota // StatusNeutral marks neutral metadata or lifecycle notes.
	StatusInfo                         // StatusInfo marks active prompts or pending tool calls.
	StatusAssistant                    // StatusAssistant marks assistant output.
	StatusSuccess                      // StatusSuccess marks completed tool calls or workflow exits.
	StatusWarning                      // StatusWarning marks canceled/non-standard settlements or wait timeouts.
	StatusFailure                      // StatusFailure marks failed tool calls, turns, or diagnostic errors.
)

// ToolArgument holds one formatted tool argument key and its full value.
type ToolArgument struct {
	// Key is the argument name.
	Key string
	// Value is the formatted argument value.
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
type SubagentCallState uint8

// Subagent call lifecycle states.
const (
	SubagentPending SubagentCallState = iota
	SubagentSucceeded
	SubagentFailed
)

// SubagentListItem holds one role entry returned by subagent_list or init.
type SubagentListItem struct {
	// Name is the subagent role identifier.
	Name string
	// Description summarizes when or how the role is used.
	Description string
}

// SubagentWorkflowItem holds one workflow entry returned by init.
type SubagentWorkflowItem struct {
	// ID is the workflow identifier.
	ID string
	// Description summarizes the workflow purpose.
	Description string
}

// SubagentWaitResult holds one settled session entry returned by subagent_wait.
type SubagentWaitResult struct {
	// ID is the session identifier that settled.
	ID string
	// Outcome is the terminal or wait outcome label.
	Outcome string
	// StoppedBy identifies who stopped the target when present.
	StoppedBy mo.Option[string]
	// Response holds the optional assistant response returned on wait completion.
	Response mo.Option[string]
}

// SubagentStatusSession holds one session entry returned by subagent_status.
type SubagentStatusSession struct {
	// ID is the session identifier.
	ID string
	// Subagent is the role name assigned to the session.
	Subagent string
	// Description is the session task summary.
	Description string
	// Status is the current runtime status label.
	Status string
	// Outcome is the settled outcome label, if any.
	Outcome string
}

// SubagentCall stores structured arguments and results for one subagent_* or init MCP tool call.
type SubagentCall struct {
	// Op identifies which init or subagent_* MCP operation was called.
	Op SubagentOp
	// State tracks whether the call is pending, succeeded, or failed.
	State SubagentCallState

	// Subagent is the requested role name for subagent_start.
	Subagent string
	// SessionID is the single target session ID for send, stop, or status calls.
	SessionID string
	// SessionIDs lists the target session IDs for subagent_wait.
	SessionIDs []string
	// Description is the task summary passed to subagent_start.
	Description string
	// CWD is the working directory passed to subagent_start.
	CWD string
	// Prompt is the initial prompt passed to subagent_start.
	Prompt string
	// Message is the follow-up message passed to subagent_send.
	Message string
	// TimeoutSeconds holds the optional wait timeout in seconds.
	TimeoutSeconds mo.Option[float64]

	// RawResult preserves unparsed tool output for fallback display.
	RawResult string
	// ErrorText holds the failure message when State is SubagentFailed.
	ErrorText string
	// InitSubagents lists the roles returned by init.
	InitSubagents []SubagentListItem
	// InitWorkflows lists the workflows returned by init.
	InitWorkflows []SubagentWorkflowItem
	// ListParsed reports whether ListItems was decoded from the subagent_list result.
	ListParsed bool
	// ListItems lists the roles returned by subagent_list.
	ListItems []SubagentListItem
	// StartedID is the session ID returned by subagent_start.
	StartedID string
	// WaitParsed reports whether WaitResults was decoded from the subagent_wait result.
	WaitParsed bool
	// WaitTimeout reports whether subagent_wait returned due to timeout.
	WaitTimeout bool
	// WaitResults holds the per-session outcomes returned by subagent_wait.
	WaitResults []SubagentWaitResult
	// WaitInactiveSessionIDs lists caller-local IDs with no running task or unread result.
	WaitInactiveSessionIDs []string
	// StatusParsed reports whether Sessions was decoded from the subagent_status result.
	StatusParsed bool
	// Sessions holds the session summaries returned by subagent_status.
	Sessions []SubagentStatusSession
	// StopOutcome holds the result label returned by subagent_stop.
	StopOutcome string
}

// WorkflowCall holds the user-facing result of a read-only workflow invocation.
type WorkflowCall struct {
	Op, State                         string             // Canonical operation and observed lifecycle state.
	WorkflowID, StageID, StageSummary string             // Workflow and current stage labels.
	RunStatus, Reason, CWD            string             // Reported state and context.
	Runs                              []WorkflowReadItem // Matching runs, or nil if no run list was parsed.
	Workflows                         []WorkflowReadItem // Available definitions, or nil if no list was parsed.
	ErrorText, RawResult              string             // Diagnostic and result fallback, respectively.
}

// WorkflowReadItem holds the display fields of a run or an available definition.
type WorkflowReadItem struct {
	WorkflowID, StageID, CWD, Description string // Labels, directory and authored description.
}

// Entry represents one projected semantic transcript item.
type Entry struct {
	// Kind selects how the entry is formatted.
	Kind EntryKind
	// Title is the entry heading line.
	Title string
	// Settlement holds an optional completion or outcome label for card headings.
	Settlement string
	// Detail carries the primary prose, subject, or message body.
	Detail string
	// Result carries the tool or command result text.
	Result string
	// Args holds structured tool arguments shown when expanded.
	Args []ToolArgument
	// Workflow carries the structured payload for WorkflowEntry items.
	Workflow mo.Option[WorkflowEvent]
	// WorkflowCall carries the read-only invocation for WorkflowEntry items.
	WorkflowCall mo.Option[WorkflowCall]
	// Subagent carries the structured payload for SubagentEntry items.
	Subagent mo.Option[SubagentCall]
	// Hidden suppresses the entry from display without dropping it from the snapshot.
	Hidden bool
	// Status classifies semantic severity or actor role independently of palette tones.
	Status EntryStatus
}

// HistorySnapshot exposes the current projected transcript entries, learned roles, and mutation counters.
type HistorySnapshot struct {
	// Entries holds the ordered projected transcript items.
	Entries []Entry
	// SubagentRoles maps session IDs to known subagent role names.
	SubagentRoles map[string]string
	// Revision increments whenever entries are appended or updated.
	Revision uint64
	// ReflowRevision increments when an existing entry mutates and requires re-rendering.
	ReflowRevision uint64
}

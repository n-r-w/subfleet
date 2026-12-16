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
type SubagentCallState uint8

// Subagent call lifecycle states.
const (
	SubagentPending SubagentCallState = iota
	SubagentSucceeded
	SubagentFailed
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

	Subagent       string
	SessionID      string
	SessionIDs     []string
	Description    string
	CWD            string
	Prompt         string
	Message        string
	Mode           string
	TimeoutSeconds mo.Option[float64]

	RawResult     string
	ErrorText     string
	InitSubagents []SubagentListItem
	InitWorkflows []SubagentWorkflowItem
	ListParsed    bool
	ListItems     []SubagentListItem
	StartedID     string
	WaitParsed    bool
	WaitTimeout   bool
	WaitResults   []SubagentWaitResult
	StatusParsed  bool
	Sessions      []SubagentStatusSession
	StopOutcome   string
}

// Entry represents one projected semantic transcript item.
type Entry struct {
	Kind       EntryKind
	Title      string
	Settlement string
	Detail     string
	Result     string
	Args       []ToolArgument
	Workflow   mo.Option[WorkflowEvent]
	Subagent   mo.Option[SubagentCall]
	Hidden     bool
	Status     EntryStatus
}

// HistorySnapshot exposes the current projected transcript entries, learned roles, and mutation counters.
type HistorySnapshot struct {
	Entries        []Entry
	SubagentRoles  map[string]string
	Revision       uint64
	ReflowRevision uint64
}

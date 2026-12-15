package history

import (
	"cmp"
	"encoding/json/v2"
	"strings"

	"github.com/samber/mo"
)

const (
	// SubagentOpInit identifies the Subfleet init MCP tool.
	SubagentOpInit = "init"
	// SubagentOpList identifies the subagent_list MCP tool.
	SubagentOpList = "subagent_list"
	// SubagentOpStart identifies the subagent_start MCP tool.
	SubagentOpStart = "subagent_start"
	// SubagentOpSend identifies the subagent_send MCP tool.
	SubagentOpSend = "subagent_send"
	// SubagentOpWait identifies the subagent_wait MCP tool.
	SubagentOpWait = "subagent_wait"
	// SubagentOpStatus identifies the subagent_status MCP tool.
	SubagentOpStatus = "subagent_status"
	// SubagentOpStop identifies the subagent_stop MCP tool.
	SubagentOpStop = "subagent_stop"

	subagentArgServerName     = "ServerName"
	subagentServerName        = "subfleet"
	subagentArgToolName       = "ToolName"
	subagentArgArguments      = "Arguments"
	subagentArgSubagent       = "subagent"
	subagentArgAgent          = "agent"
	subagentArgSessionID      = "session_id"
	subagentArgSessionIDs     = "session_ids"
	subagentArgDescription    = "description"
	subagentArgCWD            = "cwd"
	subagentArgWorkingDir     = "working_dir"
	subagentArgPrompt         = "prompt"
	subagentArgMessage        = "message"
	subagentArgMode           = "mode"
	subagentArgTimeoutSeconds = "timeout_seconds"
)

// SubagentCallState tracks whether a subagent MCP tool call is still running, succeeded, or failed.
type SubagentCallState uint8

const (
	// SubagentPending marks an in-progress subagent MCP tool call.
	SubagentPending SubagentCallState = iota
	// SubagentSucceeded marks a completed subagent MCP tool call.
	SubagentSucceeded
	// SubagentFailed marks a failed subagent MCP tool call.
	SubagentFailed
)

// SubagentListItem holds one role entry returned by subagent_list or init.
type SubagentListItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// SubagentWorkflowItem holds one workflow entry returned by init.
type SubagentWorkflowItem struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// SubagentWaitResult holds one settled session entry returned by subagent_wait.
type SubagentWaitResult struct {
	ID       string  `json:"session_id"`
	Outcome  string  `json:"outcome"`
	Response *string `json:"response,omitempty"`
}

// SubagentStatusSession holds one session entry returned by subagent_status.
type SubagentStatusSession struct {
	ID          string `json:"session_id"`
	Subagent    string `json:"subagent"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Outcome     string `json:"outcome,omitempty"`
}

// SubagentCall stores structured arguments and results for one subagent_* MCP tool call.
type SubagentCall struct {
	Op    string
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

	hasResult     bool
	RawResult     string
	ErrorText     string
	initReady     bool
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

// subagentToolOp identifies init and the six subagent_* MCP tools across backends and MCP modes.
func subagentToolOp(tool, subject string, args map[string]any) string {
	ops := []string{
		SubagentOpList,
		SubagentOpStart,
		SubagentOpSend,
		SubagentOpWait,
		SubagentOpStatus,
		SubagentOpStop,
	}
	if op := matchMCPToolOp(tool, subject, ops); op != "" {
		return op
	}
	if matchesInitTool(tool, subject, args) {
		return SubagentOpInit
	}
	if name := stringArg(args, subagentArgToolName); name != "" {
		return matchMCPToolOp(name, "", ops)
	}
	return ""
}

// matchesInitTool matches Subfleet's init tool without false-positiving on unrelated *_init tools.
func matchesInitTool(tool, subject string, args map[string]any) bool {
	if matchesInitName(canonicalMCPToolName(tool, subject)) {
		return true
	}
	name := SingleLine(stringArg(args, subagentArgToolName))
	if name == "" {
		return false
	}
	server := SingleLine(stringArg(args, subagentArgServerName))
	if server != "" && server != subagentServerName {
		return false
	}
	return matchesInitName(name)
}

func matchesInitName(name string) bool {
	if name == SubagentOpInit {
		return true
	}
	for _, sep := range []string{"_", "/", ":", "."} {
		if strings.HasSuffix(name, subagentServerName+sep+SubagentOpInit) {
			return true
		}
	}
	return false
}

// newSubagentCall initializes a pending structured subagent tool call from recorded arguments.
func newSubagentCall(op string, args map[string]any) *SubagentCall {
	call := &SubagentCall{
		Op:             op,
		State:          SubagentPending,
		Subagent:       "",
		SessionID:      "",
		SessionIDs:     nil,
		Description:    "",
		CWD:            "",
		Prompt:         "",
		Message:        "",
		Mode:           "",
		TimeoutSeconds: mo.None[float64](),
		hasResult:      false,
		RawResult:      "",
		ErrorText:      "",
		initReady:      false,
		InitSubagents:  nil,
		InitWorkflows:  nil,
		ListParsed:     false,
		ListItems:      nil,
		StartedID:      "",
		WaitParsed:     false,
		WaitTimeout:    false,
		WaitResults:    nil,
		StatusParsed:   false,
		Sessions:       nil,
		StopOutcome:    "",
	}
	call.applyArgs(args)
	return call
}

// applyArgs extracts typed tool arguments while ignoring credentials such as orchestrator_token.
func (c *SubagentCall) applyArgs(args map[string]any) {
	if len(args) == 0 {
		return
	}
	if nested, ok := args[subagentArgArguments].(map[string]any); ok {
		args = nested
	}
	c.Subagent = cmp.Or(SingleLine(stringArg(args, subagentArgSubagent)), SingleLine(stringArg(args, subagentArgAgent)))
	c.SessionID = SingleLine(stringArg(args, subagentArgSessionID))
	c.SessionIDs = stringSliceArg(args, subagentArgSessionIDs)
	c.Description = Clean(stringArg(args, subagentArgDescription))
	c.CWD = cmp.Or(SingleLine(stringArg(args, subagentArgCWD)), SingleLine(stringArg(args, subagentArgWorkingDir)))
	c.Prompt = Clean(stringArg(args, subagentArgPrompt))
	c.Message = Clean(stringArg(args, subagentArgMessage))
	c.Mode = SingleLine(stringArg(args, subagentArgMode))
	c.TimeoutSeconds = floatArg(args, subagentArgTimeoutSeconds)
}

// applyResult records the settled state and parses structured MCP output for the call.
func (c *SubagentCall) applyResult(text string, failed bool) {
	c.hasResult = true
	c.RawResult = Clean(text)
	if failed {
		c.State = SubagentFailed
		c.ErrorText = extractSubagentError(text)
		return
	}
	c.State = SubagentSucceeded
	c.ErrorText = ""
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		if c.Op == SubagentOpInit {
			c.initReady = true
		}
		return
	}
	raw := []byte(trimmed)
	switch c.Op {
	case SubagentOpInit:
		c.applyInitResult(raw)
	case SubagentOpList:
		var out struct {
			Subagents []SubagentListItem `json:"subagents"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.ListParsed = true
			c.ListItems = out.Subagents
		}
	case SubagentOpStart:
		var out struct {
			ID string `json:"session_id"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.StartedID = SingleLine(out.ID)
		}
	case SubagentOpWait:
		var out struct {
			TimedOut bool                 `json:"timed_out"`
			Results  []SubagentWaitResult `json:"results"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.WaitParsed = true
			c.WaitTimeout = out.TimedOut
			c.WaitResults = out.Results
		}
	case SubagentOpStatus:
		var out struct {
			Sessions []SubagentStatusSession `json:"sessions"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.StatusParsed = true
			c.Sessions = out.Sessions
		}
	case SubagentOpStop:
		var out struct {
			Outcome string `json:"outcome"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.StopOutcome = SingleLine(out.Outcome)
		}
	}
}

// applyInitResult marks init ready and records advertised subagents and workflows without storing the token.
func (c *SubagentCall) applyInitResult(raw []byte) {
	c.initReady = true
	var out struct {
		Subagents []SubagentListItem     `json:"subagents"`
		Workflows []SubagentWorkflowItem `json:"workflows"`
	}
	if json.Unmarshal(raw, &out) == nil {
		c.InitSubagents = out.Subagents
		c.InitWorkflows = out.Workflows
	}
}

// collectRoles invokes visit for every session_id -> role mapping revealed by this call.
func (c *SubagentCall) collectRoles(visit func(sessionID, role string)) {
	if c.Op == SubagentOpStart && c.StartedID != "" && c.Subagent != "" {
		visit(c.StartedID, c.Subagent)
	}
	if c.Op == SubagentOpStatus {
		for _, item := range c.Sessions {
			id := SingleLine(item.ID)
			role := SingleLine(item.Subagent)
			if id != "" && role != "" {
				visit(id, role)
			}
		}
	}
}

// extractSubagentError unwraps Subfleet's {"error": "..."} envelope when present.
func extractSubagentError(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed != "" {
		var out struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(trimmed), &out) == nil && strings.TrimSpace(out.Error) != "" {
			return Clean(out.Error)
		}
	}
	return Clean(text)
}

func stringArg(args map[string]any, key string) string {
	val, ok := args[key].(string)
	if !ok {
		return ""
	}
	return val
}

func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := SingleLine(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if str, isStr := item.(string); isStr {
				if s := SingleLine(str); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func floatArg(args map[string]any, key string) mo.Option[float64] {
	raw, ok := args[key]
	if !ok || raw == nil {
		return mo.None[float64]()
	}
	switch v := raw.(type) {
	case float64:
		return mo.Some(v)
	case float32:
		return mo.Some(float64(v))
	case int:
		return mo.Some(float64(v))
	case int64:
		return mo.Some(float64(v))
	default:
		return mo.None[float64]()
	}
}

// recordSubagentRoles remembers session_id -> role mappings learned from subagent_start and subagent_status calls.
func (h *History) recordSubagentRoles(call *SubagentCall) {
	if call == nil {
		return
	}
	call.collectRoles(func(sessionID, role string) {
		if h.subagentRoles == nil {
			h.subagentRoles = make(map[string]string)
		}
		if h.subagentRoles[sessionID] != role {
			h.subagentRoles[sessionID] = role
			h.markMutated()
		}
	})
}

func subagentEntryStatus(call *SubagentCall) EntryStatus {
	switch call.State {
	case SubagentFailed:
		return StatusFailure
	case SubagentSucceeded:
		if call.Op == SubagentOpWait && call.WaitTimeout {
			return StatusWarning
		}
		return StatusSuccess
	case SubagentPending:
		return StatusInfo
	default:
		return StatusInfo
	}
}

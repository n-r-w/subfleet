package watch

import (
	"cmp"
	"encoding/json/v2"
	"strings"

	"github.com/samber/mo"
)

const (
	subagentOpInit   = "init"
	subagentOpList   = "subagent_list"
	subagentOpStart  = "subagent_start"
	subagentOpSend   = "subagent_send"
	subagentOpWait   = "subagent_wait"
	subagentOpStatus = "subagent_status"
	subagentOpStop   = "subagent_stop"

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

// subagentCallState tracks whether a subagent MCP tool call is still running, succeeded, or failed.
type subagentCallState uint8

const (
	subagentPending subagentCallState = iota
	subagentSucceeded
	subagentFailed
)

// subagentListItem holds one role entry returned by subagent_list or init.
type subagentListItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// subagentWorkflowItem holds one workflow entry returned by init.
type subagentWorkflowItem struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// subagentWaitResult holds one settled session entry returned by subagent_wait.
type subagentWaitResult struct {
	ID       string  `json:"session_id"`
	Outcome  string  `json:"outcome"`
	Response *string `json:"response,omitempty"`
}

// subagentStatusSession holds one session entry returned by subagent_status.
type subagentStatusSession struct {
	ID          string `json:"session_id"`
	Subagent    string `json:"subagent"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Outcome     string `json:"outcome,omitempty"`
}

// subagentCall stores structured arguments and results for one subagent_* MCP tool call.
type subagentCall struct {
	op    string
	state subagentCallState

	subagent       string
	sessionID      string
	sessionIDs     []string
	description    string
	cwd            string
	prompt         string
	message        string
	mode           string
	timeoutSeconds mo.Option[float64]

	hasResult     bool
	rawResult     string
	errorText     string
	initReady     bool
	initSubagents []subagentListItem
	initWorkflows []subagentWorkflowItem
	listParsed    bool
	listItems     []subagentListItem
	startedID     string
	waitParsed    bool
	waitTimeout   bool
	waitResults   []subagentWaitResult
	statusParsed  bool
	sessions      []subagentStatusSession
	stopOutcome   string
}

// subagentToolOp identifies init and the six subagent_* MCP tools across backends and MCP modes.
func subagentToolOp(tool, subject string, args map[string]any) string {
	ops := []string{
		subagentOpList,
		subagentOpStart,
		subagentOpSend,
		subagentOpWait,
		subagentOpStatus,
		subagentOpStop,
	}
	if op := matchMCPToolOp(tool, subject, ops); op != "" {
		return op
	}
	if matchesInitTool(tool, subject, args) {
		return subagentOpInit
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
	name := singleLine(stringArg(args, subagentArgToolName))
	if name == "" {
		return false
	}
	server := singleLine(stringArg(args, subagentArgServerName))
	if server != "" && server != subagentServerName {
		return false
	}
	return matchesInitName(name)
}

func matchesInitName(name string) bool {
	if name == subagentOpInit {
		return true
	}
	for _, sep := range []string{"_", "/", ":", "."} {
		if strings.HasSuffix(name, subagentServerName+sep+subagentOpInit) {
			return true
		}
	}
	return false
}

// newSubagentCall initializes a pending structured subagent tool call from recorded arguments.
func newSubagentCall(op string, args map[string]any) *subagentCall {
	call := &subagentCall{
		op:             op,
		state:          subagentPending,
		subagent:       "",
		sessionID:      "",
		sessionIDs:     nil,
		description:    "",
		cwd:            "",
		prompt:         "",
		message:        "",
		mode:           "",
		timeoutSeconds: mo.None[float64](),
		hasResult:      false,
		rawResult:      "",
		errorText:      "",
		initReady:      false,
		initSubagents:  nil,
		initWorkflows:  nil,
		listParsed:     false,
		listItems:      nil,
		startedID:      "",
		waitParsed:     false,
		waitTimeout:    false,
		waitResults:    nil,
		statusParsed:   false,
		sessions:       nil,
		stopOutcome:    "",
	}
	call.applyArgs(args)
	return call
}

// applyArgs extracts typed tool arguments while ignoring credentials such as orchestrator_token.
func (c *subagentCall) applyArgs(args map[string]any) {
	if len(args) == 0 {
		return
	}
	if nested, ok := args[subagentArgArguments].(map[string]any); ok {
		args = nested
	}
	c.subagent = cmp.Or(singleLine(stringArg(args, subagentArgSubagent)), singleLine(stringArg(args, subagentArgAgent)))
	c.sessionID = singleLine(stringArg(args, subagentArgSessionID))
	c.sessionIDs = stringSliceArg(args, subagentArgSessionIDs)
	c.description = clean(stringArg(args, subagentArgDescription))
	c.cwd = cmp.Or(singleLine(stringArg(args, subagentArgCWD)), singleLine(stringArg(args, subagentArgWorkingDir)))
	c.prompt = clean(stringArg(args, subagentArgPrompt))
	c.message = clean(stringArg(args, subagentArgMessage))
	c.mode = singleLine(stringArg(args, subagentArgMode))
	c.timeoutSeconds = floatArg(args, subagentArgTimeoutSeconds)
}

// applyResult records the settled state and parses structured MCP output for the call.
func (c *subagentCall) applyResult(text string, failed bool) {
	c.hasResult = true
	c.rawResult = clean(text)
	if failed {
		c.state = subagentFailed
		c.errorText = extractSubagentError(text)
		return
	}
	c.state = subagentSucceeded
	c.errorText = ""
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		if c.op == subagentOpInit {
			c.initReady = true
		}
		return
	}
	raw := []byte(trimmed)
	switch c.op {
	case subagentOpInit:
		c.applyInitResult(raw)
	case subagentOpList:
		var out struct {
			Subagents []subagentListItem `json:"subagents"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.listParsed = true
			c.listItems = out.Subagents
		}
	case subagentOpStart:
		var out struct {
			ID string `json:"session_id"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.startedID = singleLine(out.ID)
		}
	case subagentOpWait:
		var out struct {
			TimedOut bool                 `json:"timed_out"`
			Results  []subagentWaitResult `json:"results"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.waitParsed = true
			c.waitTimeout = out.TimedOut
			c.waitResults = out.Results
		}
	case subagentOpStatus:
		var out struct {
			Sessions []subagentStatusSession `json:"sessions"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.statusParsed = true
			c.sessions = out.Sessions
		}
	case subagentOpStop:
		var out struct {
			Outcome string `json:"outcome"`
		}
		if json.Unmarshal(raw, &out) == nil {
			c.stopOutcome = singleLine(out.Outcome)
		}
	}
}

// applyInitResult marks init ready and records advertised subagents and workflows without storing the token.
func (c *subagentCall) applyInitResult(raw []byte) {
	c.initReady = true
	var out struct {
		Subagents []subagentListItem     `json:"subagents"`
		Workflows []subagentWorkflowItem `json:"workflows"`
	}
	if json.Unmarshal(raw, &out) == nil {
		c.initSubagents = out.Subagents
		c.initWorkflows = out.Workflows
	}
}

// collectRoles invokes visit for every session_id -> role mapping revealed by this call.
func (c *subagentCall) collectRoles(visit func(sessionID, role string)) {
	if c.op == subagentOpStart && c.startedID != "" && c.subagent != "" {
		visit(c.startedID, c.subagent)
	}
	if c.op == subagentOpStatus {
		for _, item := range c.sessions {
			id := singleLine(item.ID)
			role := singleLine(item.Subagent)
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
			return clean(out.Error)
		}
	}
	return clean(text)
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
			if s := singleLine(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if str, isStr := item.(string); isStr {
				if s := singleLine(str); s != "" {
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

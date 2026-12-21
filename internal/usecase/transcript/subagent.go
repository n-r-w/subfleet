package transcript

import (
	"cmp"
	"encoding/json/v2"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Tool argument and MCP response payload field names inspected when projecting subagent calls.
const (
	subagentArgSubagent       = "subagent"
	subagentArgAgent          = "agent"
	subagentArgSessionID      = "session_id"
	subagentArgSessionIDs     = "session_ids"
	subagentArgDescription    = "description"
	subagentArgCWD            = "cwd"
	subagentArgWorkingDir     = "working_dir"
	subagentArgPrompt         = "prompt"
	subagentArgMessage        = "message"
	subagentArgTimeoutSeconds = "timeout_seconds"

	subagentFieldSubagents = "subagents"
	subagentFieldWorkflows = "workflows"
	subagentFieldName      = "name"
	subagentFieldID        = "id"
	subagentFieldTimedOut  = "timed_out"
	subagentFieldResults   = "results"
	subagentFieldOutcome   = "outcome"
	subagentFieldResponse  = "response"
	subagentFieldStoppedBy = "stopped_by"
	subagentFieldInactive  = "inactive_session_ids"
	subagentFieldNotice    = "notice"
	subagentFieldSessions  = "sessions"
	subagentFieldStatus    = "status"
)

// subagentToolOp classifies exact canonical Subfleet delegation operations.
func subagentToolOp(server, tool string) SubagentOp {
	if subfleetmcp.IsSubfleet(server) {
		switch op := SubagentOp(tool); op {
		case SubagentOpInit, SubagentOpList, SubagentOpStart, SubagentOpSend,
			SubagentOpWait, SubagentOpStatus, SubagentOpStop:
			return op
		}
	}
	return ""
}

// ParseSubagentCall projects a canonical Subfleet invocation without exposing opaque arguments.
func ParseSubagentCall(
	server, tool string, state SubagentCallState, args map[string]any, payload string,
) (SubagentCall, bool) {
	op := subagentToolOp(server, tool)
	if op == "" {
		return SubagentCall{}, false
	}
	call := newSubagentCall(op, args)
	if state != SubagentPending {
		applySubagentResult(&call, payload, state == SubagentFailed)
	}
	return call, true
}

// newSubagentCall initializes a pending structured subagent tool call from recorded arguments.
func newSubagentCall(op SubagentOp, args map[string]any) SubagentCall {
	call := SubagentCall{
		Op:                     op,
		State:                  SubagentPending,
		TargetRole:             "",
		TargetSessionID:        "",
		SessionIDs:             nil,
		CWD:                    "",
		Description:            "",
		Prompt:                 "",
		Message:                "",
		TimeoutSeconds:         mo.None[float64](),
		RawResult:              "",
		ErrorText:              "",
		ListParsed:             false,
		StartedID:              "",
		WaitParsed:             false,
		WaitTimeout:            false,
		StatusParsed:           false,
		StopOutcome:            "",
		WaitResults:            nil,
		WaitInactiveSessionIDs: nil,
		Sessions:               nil,
		InitSubagents:          nil,
		ListItems:              nil,
		AvailableWorkflows:     nil,
	}
	applySubagentArgs(&call, args)
	return call
}

// applySubagentArgs extracts typed tool arguments while omitting opaque fields such as orchestrator_token.
func applySubagentArgs(c *SubagentCall, args map[string]any) {
	if len(args) == 0 {
		return
	}
	c.TargetRole = cmp.Or(
		collapseWhitespace(stringArg(args, subagentArgSubagent)),
		collapseWhitespace(stringArg(args, subagentArgAgent)),
	)
	c.TargetSessionID = collapseWhitespace(stringArg(args, subagentArgSessionID))
	c.SessionIDs = stringSliceArg(args, subagentArgSessionIDs)
	c.Description = normalizeNewlines(stringArg(args, subagentArgDescription))
	c.CWD = cmp.Or(
		collapseWhitespace(stringArg(args, subagentArgCWD)),
		collapseWhitespace(stringArg(args, subagentArgWorkingDir)),
	)
	c.Prompt = normalizeNewlines(stringArg(args, subagentArgPrompt))
	c.Message = normalizeNewlines(stringArg(args, subagentArgMessage))
	c.TimeoutSeconds = floatArg(args, subagentArgTimeoutSeconds)
}

// applySubagentResult records the settled state and parses structured MCP output for the call.
// Init never exposes the raw credential; wait output omits MCP notice prose.
func applySubagentResult(c *SubagentCall, text string, failed bool) {
	if c.Op != SubagentOpInit {
		c.RawResult = normalizeNewlines(text)
	}
	if c.Op == SubagentOpWait {
		c.RawResult = waitResultWithoutNotice(c.RawResult)
	}
	if failed {
		c.State = SubagentFailed
		c.ErrorText = extractSubagentError(text, c.Op)
		return
	}
	c.State = SubagentSucceeded
	c.ErrorText = ""
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	if payload, ok := decodeJSONObject([]byte(trimmed)); ok {
		applySubagentPayload(c, payload)
	}
}

// applySubagentPayload populates operation-specific structured fields from a normalized JSON payload.
func applySubagentPayload(c *SubagentCall, obj map[string]any) {
	switch c.Op {
	case SubagentOpInit:
		c.InitSubagents = parseSubagentListItems(obj, subagentFieldSubagents)
		c.AvailableWorkflows = parseSubagentWorkflowItems(obj, subagentFieldWorkflows)
	case SubagentOpList:
		if _, hasKey := obj[subagentFieldSubagents]; hasKey {
			c.ListParsed = true
			c.ListItems = parseSubagentListItems(obj, subagentFieldSubagents)
		}
	case SubagentOpStart:
		c.StartedID = collapseWhitespace(stringArg(obj, subagentArgSessionID))
	case SubagentOpWait:
		if _, hasKey := obj[subagentFieldResults]; hasKey {
			c.WaitParsed = true
			c.WaitTimeout = boolArg(obj, subagentFieldTimedOut)
			c.WaitResults = parseSubagentWaitResults(obj, subagentFieldResults)
			c.WaitInactiveSessionIDs = stringSliceArg(obj, subagentFieldInactive)
		}
	case SubagentOpStatus:
		if _, hasKey := obj[subagentFieldSessions]; hasKey {
			c.StatusParsed = true
			c.Sessions = parseSubagentStatusSessions(obj, subagentFieldSessions)
		}
	case SubagentOpStop:
		c.StopOutcome = collapseWhitespace(stringArg(obj, subagentFieldOutcome))
	case SubagentOpSend:
		// An empty object is the standard acknowledgement, not unparsed output.
		if len(obj) == 0 {
			c.RawResult = ""
		}
	}
}

// waitResultWithoutNotice keeps an unstructured display fallback without MCP notice prose.
func waitResultWithoutNotice(text string) string {
	obj, ok := decodeJSONObject([]byte(text))
	if !ok {
		return text
	}
	if _, present := obj[subagentFieldNotice]; !present {
		return text
	}
	delete(obj, subagentFieldNotice)
	encoded, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// parseSubagentListItems extracts subagent role entries from the object array stored at key.
func parseSubagentListItems(obj map[string]any, key string) []SubagentListItem {
	rawItems := objectSliceArg(obj, key)
	if len(rawItems) == 0 {
		return nil
	}
	items := make([]SubagentListItem, 0, len(rawItems))
	for _, item := range rawItems {
		items = append(items, SubagentListItem{
			Name:        stringArg(item, subagentFieldName),
			Description: stringArg(item, subagentArgDescription),
		})
	}
	return items
}

// parseSubagentWorkflowItems extracts workflow summary entries from the object array stored at key.
func parseSubagentWorkflowItems(obj map[string]any, key string) []SubagentWorkflowItem {
	rawItems := objectSliceArg(obj, key)
	if len(rawItems) == 0 {
		return nil
	}
	items := make([]SubagentWorkflowItem, 0, len(rawItems))
	for _, item := range rawItems {
		items = append(items, SubagentWorkflowItem{
			ID:          stringArg(item, subagentFieldID),
			Description: stringArg(item, subagentArgDescription),
		})
	}
	return items
}

// parseSubagentWaitResults extracts settled session results from the object array stored at key.
func parseSubagentWaitResults(obj map[string]any, key string) []SubagentWaitResult {
	rawItems := objectSliceArg(obj, key)
	if len(rawItems) == 0 {
		return nil
	}
	items := make([]SubagentWaitResult, 0, len(rawItems))
	for _, item := range rawItems {
		items = append(items, SubagentWaitResult{
			ID:        stringArg(item, subagentArgSessionID),
			Outcome:   stringArg(item, subagentFieldOutcome),
			StoppedBy: optionalStringArg(item, subagentFieldStoppedBy),
			Response:  optionalStringArg(item, subagentFieldResponse),
		})
	}
	return items
}

// parseSubagentStatusSessions extracts session status rows from the object array stored at key.
func parseSubagentStatusSessions(obj map[string]any, key string) []SubagentStatusSession {
	rawItems := objectSliceArg(obj, key)
	if len(rawItems) == 0 {
		return nil
	}
	items := make([]SubagentStatusSession, 0, len(rawItems))
	for _, item := range rawItems {
		items = append(items, SubagentStatusSession{
			ID:          stringArg(item, subagentArgSessionID),
			Subagent:    stringArg(item, subagentArgSubagent),
			Description: stringArg(item, subagentArgDescription),
			Status:      stringArg(item, subagentFieldStatus),
			Outcome:     stringArg(item, subagentFieldOutcome),
		})
	}
	return items
}

// collectSubagentRoles invokes visit for every session_id -> role mapping revealed by this call.
func collectSubagentRoles(c *SubagentCall, visit func(sessionID, role string)) {
	if c.Op == SubagentOpStart && c.StartedID != "" && c.TargetRole != "" {
		visit(c.StartedID, c.TargetRole)
	}
	if c.Op == SubagentOpStatus {
		for _, item := range c.Sessions {
			id := collapseWhitespace(item.ID)
			role := collapseWhitespace(item.Subagent)
			if id != "" && role != "" {
				visit(id, role)
			}
		}
	}
}

// extractSubagentError reads a canonical error field or retains the normalized diagnostic.
func extractSubagentError(text string, op SubagentOp) string {
	if detail := subfleetmcp.ToolErrorMessage(text); strings.TrimSpace(detail) != "" {
		return normalizeNewlines(detail)
	}
	if op == SubagentOpInit {
		// An init object or array may carry the issued credential; only its typed error belongs in the card.
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			return ""
		}
	}
	return normalizeNewlines(text)
}

// recordSubagentRoles remembers session_id -> role mappings learned from subagent_start and subagent_status calls.
func (p *Projector) recordSubagentRoles(call *SubagentCall) bool {
	if call == nil {
		return false
	}
	changed := false
	collectSubagentRoles(call, func(sessionID, role string) {
		if p.subagentRoles == nil {
			p.subagentRoles = make(map[string]string)
		}
		if p.subagentRoles[sessionID] != role {
			p.subagentRoles[sessionID] = role
			p.markMutated()
			changed = true
		}
	})
	return changed
}

// subagentEntryStatus maps a subagent call state and wait-timeout flag to its semantic EntryStatus.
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

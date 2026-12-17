package transcript

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"strconv"
	"strings"

	"github.com/samber/mo"
)

const (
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

	subagentFieldSubagents         = "subagents"
	subagentFieldWorkflows         = "workflows"
	subagentFieldName              = "name"
	subagentFieldID                = "id"
	subagentFieldTimedOut          = "timed_out"
	subagentFieldResults           = "results"
	subagentFieldOutcome           = "outcome"
	subagentFieldResponse          = "response"
	subagentFieldSessions          = "sessions"
	subagentFieldStatus            = "status"
	subagentFieldError             = "error"
	subagentFieldStructuredContent = "structuredContent"
	subagentFieldDetails           = "details"
	subagentFieldContent           = "content"
	subagentFieldType              = "type"
	subagentFieldText              = "text"
	subagentFieldIsError           = "isError"
	subagentBlockTypeText          = "text"
)

// subagentToolOp identifies init and the six subagent_* MCP tools across backends and MCP modes.
func subagentToolOp(tool, subject string, args map[string]any) SubagentOp {
	ops := []string{
		string(SubagentOpList),
		string(SubagentOpStart),
		string(SubagentOpSend),
		string(SubagentOpWait),
		string(SubagentOpStatus),
		string(SubagentOpStop),
	}
	if op := matchMCPToolOp(tool, subject, ops); op != "" {
		return SubagentOp(op)
	}
	if matchesInitTool(tool, subject, args) {
		return SubagentOpInit
	}
	if name := stringArg(args, subagentArgToolName); name != "" {
		return SubagentOp(matchMCPToolOp(name, "", ops))
	}
	return ""
}

// matchesInitTool matches Subfleet's init tool without false-positiving on unrelated *_init tools.
func matchesInitTool(tool, subject string, args map[string]any) bool {
	if matchesInitName(canonicalMCPToolName(tool, subject)) {
		return true
	}
	name := collapseWhitespace(stringArg(args, subagentArgToolName))
	if name == "" {
		return false
	}
	server := collapseWhitespace(stringArg(args, subagentArgServerName))
	if server != "" && server != subagentServerName {
		return false
	}
	return matchesInitName(name)
}

func matchesInitName(name string) bool {
	const initName = string(SubagentOpInit)
	if name == initName {
		return true
	}
	for _, sep := range []string{"__", "_", "/", ":", "."} {
		if strings.HasSuffix(name, subagentServerName+sep+initName) {
			return true
		}
	}
	return false
}

// newSubagentCall initializes a pending structured subagent tool call from recorded arguments.
func newSubagentCall(op SubagentOp, args map[string]any) SubagentCall {
	call := SubagentCall{
		Op:                 op,
		State:              SubagentPending,
		TargetRole:         "",
		TargetSessionID:    "",
		SessionIDs:         nil,
		CWD:                "",
		Description:        "",
		Prompt:             "",
		Message:            "",
		Mode:               "",
		TimeoutSeconds:     mo.None[float64](),
		RawResult:          "",
		ErrorText:          "",
		ListParsed:         false,
		StartedID:          "",
		WaitParsed:         false,
		WaitTimeout:        false,
		StatusParsed:       false,
		StopOutcome:        "",
		WaitResults:        nil,
		Sessions:           nil,
		InitSubagents:      nil,
		ListItems:          nil,
		AvailableWorkflows: nil,
	}
	applySubagentArgs(&call, args)
	return call
}

// applySubagentArgs extracts typed tool arguments while omitting opaque fields such as orchestrator_token.
func applySubagentArgs(c *SubagentCall, args map[string]any) {
	if len(args) == 0 {
		return
	}
	if nested, ok := args[subagentArgArguments].(map[string]any); ok {
		args = nested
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
	c.Mode = collapseWhitespace(stringArg(args, subagentArgMode))
	c.TimeoutSeconds = floatArg(args, subagentArgTimeoutSeconds)
}

// applySubagentResult records the settled state and parses structured MCP output for the call.
// For SubagentOpInit, RawResult stays empty so opaque orchestrator_token strings do not clutter UI cards.
func applySubagentResult(c *SubagentCall, text string, failed bool) {
	if c.Op != SubagentOpInit {
		c.RawResult = normalizeNewlines(text)
	}
	if failed {
		c.State = SubagentFailed
		c.ErrorText = extractSubagentError(text)
		return
	}
	c.State = SubagentSucceeded
	c.ErrorText = ""
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	outer, ok := decodeJSONObject([]byte(trimmed))
	if !ok {
		return
	}
	if boolArg(outer, subagentFieldIsError) {
		c.State = SubagentFailed
		c.ErrorText = extractSubagentError(text)
		return
	}
	obj := unwrapSubagentPayload(outer, c.Op)
	applySubagentPayload(c, obj)
}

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
		}
	case SubagentOpStatus:
		if _, hasKey := obj[subagentFieldSessions]; hasKey {
			c.StatusParsed = true
			c.Sessions = parseSubagentStatusSessions(obj, subagentFieldSessions)
		}
	case SubagentOpStop:
		c.StopOutcome = collapseWhitespace(stringArg(obj, subagentFieldOutcome))
	case SubagentOpSend:
	}
}

// unwrapSubagentPayload extracts the structured Subfleet payload from a direct JSON object
// or native MCP response envelope (structuredContent, details, or content text blocks).
func unwrapSubagentPayload(obj map[string]any, op SubagentOp) map[string]any {
	if hasExpectedSubagentPayloadKey(obj, op) {
		return obj
	}
	if sc, ok := obj[subagentFieldStructuredContent].(map[string]any); ok {
		if hasExpectedSubagentPayloadKey(sc, op) {
			return sc
		}
	}
	if details, ok := obj[subagentFieldDetails].(map[string]any); ok {
		if hasExpectedSubagentPayloadKey(details, op) {
			return details
		}
		if sc, hasSC := details[subagentFieldStructuredContent].(map[string]any); hasSC {
			if hasExpectedSubagentPayloadKey(sc, op) {
				return sc
			}
		}
	}
	for _, block := range objectSliceArg(obj, subagentFieldContent) {
		if stringArg(block, subagentFieldType) != subagentBlockTypeText {
			continue
		}
		blockText := strings.TrimSpace(stringArg(block, subagentFieldText))
		if blockText == "" {
			continue
		}
		if inner, ok := decodeJSONObject([]byte(blockText)); ok {
			if hasExpectedSubagentPayloadKey(inner, op) {
				return inner
			}
		}
	}
	return obj
}

func hasExpectedSubagentPayloadKey(obj map[string]any, op SubagentOp) bool {
	switch op {
	case SubagentOpInit:
		_, hasSubagents := obj[subagentFieldSubagents]
		_, hasWorkflows := obj[subagentFieldWorkflows]
		return hasSubagents || hasWorkflows
	case SubagentOpList:
		_, ok := obj[subagentFieldSubagents]
		return ok
	case SubagentOpStart:
		_, ok := obj[subagentArgSessionID]
		return ok
	case SubagentOpWait:
		_, ok := obj[subagentFieldResults]
		return ok
	case SubagentOpStatus:
		_, ok := obj[subagentFieldSessions]
		return ok
	case SubagentOpStop:
		_, ok := obj[subagentFieldOutcome]
		return ok
	case SubagentOpSend:
		return false
	default:
		return false
	}
}

func decodeJSONObject(raw []byte) (map[string]any, bool) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false
	}
	return obj, true
}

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

func parseSubagentWaitResults(obj map[string]any, key string) []SubagentWaitResult {
	rawItems := objectSliceArg(obj, key)
	if len(rawItems) == 0 {
		return nil
	}
	items := make([]SubagentWaitResult, 0, len(rawItems))
	for _, item := range rawItems {
		items = append(items, SubagentWaitResult{
			ID:       stringArg(item, subagentArgSessionID),
			Outcome:  stringArg(item, subagentFieldOutcome),
			Response: optionalStringArg(item, subagentFieldResponse),
		})
	}
	return items
}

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

// extractSubagentError unwraps Subfleet's {"error": "..."} envelope or MCP error content blocks when present.
func extractSubagentError(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed != "" {
		if obj, ok := decodeJSONObject([]byte(trimmed)); ok {
			if errText := extractErrorFieldFromEnvelope(obj); errText != "" {
				return normalizeNewlines(errText)
			}
		}
	}
	return normalizeNewlines(text)
}

func extractErrorFieldFromEnvelope(obj map[string]any) string {
	if errText := stringArg(obj, subagentFieldError); strings.TrimSpace(errText) != "" {
		return errText
	}
	if sc, ok := obj[subagentFieldStructuredContent].(map[string]any); ok {
		if errText := stringArg(sc, subagentFieldError); strings.TrimSpace(errText) != "" {
			return errText
		}
	}
	if details, ok := obj[subagentFieldDetails].(map[string]any); ok {
		if errText := stringArg(details, subagentFieldError); strings.TrimSpace(errText) != "" {
			return errText
		}
	}
	var plainParts []string
	for _, block := range objectSliceArg(obj, subagentFieldContent) {
		if stringArg(block, subagentFieldType) != subagentBlockTypeText {
			continue
		}
		blockText := strings.TrimSpace(stringArg(block, subagentFieldText))
		if blockText == "" {
			continue
		}
		if inner, ok := decodeJSONObject([]byte(blockText)); ok {
			if errText := stringArg(inner, subagentFieldError); strings.TrimSpace(errText) != "" {
				return errText
			}
		}
		plainParts = append(plainParts, blockText)
	}
	if len(plainParts) > 0 {
		return strings.Join(plainParts, "\n")
	}
	return ""
}

func stringArg(args map[string]any, key string) string {
	val, ok := args[key].(string)
	if !ok {
		return ""
	}
	return val
}

func optionalStringArg(args map[string]any, key string) mo.Option[string] {
	raw, exists := args[key]
	if !exists || raw == nil {
		return mo.None[string]()
	}
	val, ok := raw.(string)
	if !ok {
		return mo.None[string]()
	}
	return mo.Some(val)
}

func boolArg(args map[string]any, key string) bool {
	val, ok := args[key].(bool)
	return ok && val
}

func objectSliceArg(args map[string]any, key string) []map[string]any {
	raw, ok := args[key].([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, elem := range raw {
		if obj, isObj := elem.(map[string]any); isObj {
			out = append(out, obj)
		}
	}
	return out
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
			if s := collapseWhitespace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if str, isStr := item.(string); isStr {
				if s := collapseWhitespace(str); s != "" {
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
	case jsontext.Value:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return mo.None[float64]()
		}
		return mo.Some(parsed)
	default:
		return mo.None[float64]()
	}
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

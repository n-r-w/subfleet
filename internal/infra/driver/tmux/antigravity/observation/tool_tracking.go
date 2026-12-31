package observation

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/antigravity/mcptool"
)

// Tool statuses, background task control keys, and system message envelope markers.
const (
	statusDone        = "DONE"        // statusDone marks a completed tool step.
	statusRunning     = "RUNNING"     // statusRunning marks a tool step that moved to a background task.
	statusError       = "ERROR"       // statusError marks a failed tool step.
	statusInvalid     = "INVALID"     // statusInvalid marks an invalid tool call step.
	statusCanceled    = "CANCELED"    // statusCanceled marks a canceled tool step.
	statusHalted      = "HALTED"      // statusHalted marks a halted tool step.
	statusInterrupted = "INTERRUPTED" // statusInterrupted marks an interrupted tool step.
	statusCleared     = "CLEARED"     // statusCleared marks a cleared tool step.

	manageTaskToolName    = "manage_task" // manageTaskToolName identifies background task control calls.
	manageTaskActionKey   = "Action"      // manageTaskActionKey selects the manage_task operation.
	manageTaskKillAction  = "kill"        // manageTaskKillAction terminates a background task.
	manageTaskIDKey       = "TaskId"      // manageTaskIDKey identifies the background task target.
	systemSenderName      = "system"      // systemSenderName identifies runtime-level bulk notices.
	systemMessageCloseTag = "</SYSTEM_MESSAGE>"
	messageEnvelopePrefix = "[Message]"
	senderFieldPrefix     = "sender="
	contentFieldMarker    = "content="
	backgroundSettledNote = "Tool remained in background when the turn settled."
)

// Regular expressions matching background task lifecycle payloads in transcript records.
var (
	// backgroundTaskIDPattern extracts the task_id from a GENERIC RUNNING content payload.
	backgroundTaskIDPattern = regexp.MustCompile(`background task with task id:\s*(\S+)`)
	// bulkTasksStoppedPattern matches Antigravity's bulk background task termination notice.
	bulkTasksStoppedPattern = regexp.MustCompile(
		`(?i)\[Notice\]\s+All your (?:subagents and )?background tasks have been stopped`,
	)
	// exitCodePattern matches non-zero exit codes in SYSTEM_MESSAGE completion bodies.
	exitCodePattern = regexp.MustCompile(`(?i)command exited with code\s+(\d+)`)
)

// pendingCall tracks one foreground tool call awaiting its matching GENERIC record.
type pendingCall struct {
	ToolID     string `json:"tool_id"`                // ToolID is the synthetic identifier emitted on ToolCall.
	ToolServer string `json:"tool_server,omitempty"`  // ToolServer is the canonical MCP server when known.
	Tool       string `json:"tool"`                   // Tool is the invoked tool name.
	StepIndex  *int64 `json:"step_index,omitempty"`   // StepIndex is the expected matching GENERIC step index.
	KillTaskID string `json:"kill_task_id,omitempty"` // KillTaskID names the background task targeted by kill.
	MCP        bool   `json:"mcp,omitempty"`          // MCP records recognized MCP calls, including unqualified calls.
}

// backgroundTask links an active Antigravity background task_id to its emitted synthetic tool_id.
type backgroundTask struct {
	TaskID     string `json:"task_id"`               // TaskID is the native background task identifier.
	ToolID     string `json:"tool_id"`               // ToolID is the synthetic ToolCall identifier awaiting closure.
	ToolServer string `json:"tool_server,omitempty"` // ToolServer is the canonical MCP server when known.
	Tool       string `json:"tool"`                  // Tool is the invoked tool name.
}

// result closes the tracked tool invocation with its original identity.
func (task backgroundTask) result(text string, failed bool) execution.Progress {
	return execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  task.ToolServer,
		ToolOutput:  "",
		Kind:        execution.ToolResult,
		Text:        text,
		Tool:        task.Tool,
		ToolID:      task.ToolID,
		Subject:     "",
		Args:        nil,
		Failed:      failed,
	}
}

// closingBackgroundProgress builds settlement-only ToolResult entries for still-open backgrounded calls.
func (c *checkpoint) closingBackgroundProgress() []execution.Progress {
	if len(c.BackgroundTasks) == 0 {
		return nil
	}
	entries := make([]execution.Progress, 0, len(c.BackgroundTasks))
	for _, task := range c.BackgroundTasks {
		entries = append(entries, task.result(backgroundSettledNote, false))
	}
	return entries
}

// applyGeneric pairs a GENERIC tool record by step index (falling back only when step_index is absent).
func (c *checkpoint) applyGeneric(r recordBody, progress *[]execution.Progress) {
	if !isHandledGenericStatus(r.Status) || len(c.PendingCalls) == 0 {
		return
	}
	idx := c.matchPendingCall(r.StepIndex)
	if idx < 0 {
		return
	}
	matched := c.PendingCalls[idx]
	c.PendingCalls = slices.Delete(c.PendingCalls, idx, idx+1)

	content := diagnosticText(r.Content)
	if r.Status == statusRunning {
		taskID := extractBackgroundTaskID(content, r.StepIndex, matched.ToolID)
		c.BackgroundTasks = append(c.BackgroundTasks, backgroundTask{
			TaskID:     taskID,
			ToolID:     matched.ToolID,
			ToolServer: matched.ToolServer,
			Tool:       matched.Tool,
		})
		*progress = append(*progress, execution.Progress{
			NestedTools: nil,
			Kind:        execution.ToolCall,
			ToolID:      matched.ToolID,
			ToolServer:  matched.ToolServer,
			Tool:        matched.Tool,
			Background:  true,
			Text:        "",
			ToolOutput:  "",
			Failed:      false,
			Subject:     "",
			Args:        nil,
		})
		return
	}

	failed := r.Status != statusDone
	detail := diagnosticText(r.Error)
	if failed && detail == "" {
		detail = r.Status
	}
	if detail != "" && content != "" {
		detail += "\n"
	}
	// Keep both native fields in Text even when one contains an MCP envelope.
	text := detail + content
	var output string
	if matched.MCP {
		contentOutput, contentFailed := mcptool.Result(r.Content)
		errorOutput, errorFailed := mcptool.Result(r.Error)
		output = cmp.Or(contentOutput, errorOutput)
		failed = failed || contentFailed || errorFailed
		if output == text {
			output = ""
		}
	}
	*progress = append(*progress, execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  matched.ToolServer,
		ToolOutput:  output,
		Kind:        execution.ToolResult,
		Text:        text,
		Tool:        matched.Tool,
		ToolID:      matched.ToolID,
		Subject:     "",
		Args:        nil,
		Failed:      failed,
	})
	if !failed && matched.KillTaskID != "" {
		c.resolveBackgroundTask(matched.KillTaskID, false, "", progress)
	}
}

// isHandledGenericStatus reports whether a GENERIC record transitions a pending foreground tool call.
func isHandledGenericStatus(raw string) bool {
	switch raw {
	case statusDone, statusRunning, statusError, statusInvalid, statusCanceled,
		statusHalted, statusInterrupted, statusCleared:
		return true
	default:
		return false
	}
}

// matchPendingCall finds the pending foreground call matching stepIndex or the oldest step-less call.
func (c *checkpoint) matchPendingCall(stepIndex *int64) int {
	if stepIndex != nil {
		for i := range c.PendingCalls {
			if c.PendingCalls[i].StepIndex != nil && *c.PendingCalls[i].StepIndex == *stepIndex {
				return i
			}
		}
		return -1
	}
	for i := range c.PendingCalls {
		if c.PendingCalls[i].StepIndex == nil {
			return i
		}
	}
	return -1
}

// extractBackgroundTaskID parses the native background task_id or builds a unique fallback key.
func extractBackgroundTaskID(content string, stepIndex *int64, toolID string) string {
	const captureGroups = 2
	if match := backgroundTaskIDPattern.FindStringSubmatch(content); len(match) == captureGroups {
		if cleaned := strings.TrimRight(match[1], `.,;:"')}]`); cleaned != "" {
			return cleaned
		}
	}
	if stepIndex != nil {
		return "step:" + strconv.FormatInt(*stepIndex, 10)
	}
	return "tool:" + toolID
}

// applySystemMessage closes tracked background tasks when completion or bulk-stop notices arrive.
func (c *checkpoint) applySystemMessage(r recordBody, progress *[]execution.Progress) {
	if len(c.BackgroundTasks) == 0 {
		return
	}
	sender, body, ok := parseSystemMessageEnvelope(diagnosticText(r.Content))
	if !ok {
		return
	}
	if sender == systemSenderName && bulkTasksStoppedPattern.MatchString(body) {
		for _, task := range c.BackgroundTasks {
			*progress = append(*progress, task.result("", false))
		}
		c.BackgroundTasks = nil
		return
	}
	closed, failed := classifyTaskCompletionNotice(strings.TrimSpace(body))
	if !closed {
		return
	}
	c.resolveBackgroundTask(sender, failed, body, progress)
}

// resolveBackgroundTask removes a tracked background task by exact ID or "/<target>" suffix and emits ToolResult.
func (c *checkpoint) resolveBackgroundTask(target string, failed bool, text string, progress *[]execution.Progress) {
	for i := range c.BackgroundTasks {
		task := c.BackgroundTasks[i]
		if task.TaskID == target || strings.HasSuffix(task.TaskID, "/"+target) {
			c.BackgroundTasks = slices.Delete(c.BackgroundTasks, i, i+1)
			*progress = append(*progress, task.result(text, failed))
			return
		}
	}
}

// parseSystemMessageEnvelope unwraps optional <SYSTEM_MESSAGE> tags and extracts sender and content body.
func parseSystemMessageEnvelope(raw string) (sender, body string, ok bool) {
	if inner, wrapped := strings.CutSuffix(strings.TrimSpace(raw), systemMessageCloseTag); wrapped {
		raw = strings.TrimSuffix(inner, "\n")
	}
	_, rest, found := strings.Cut(raw, messageEnvelopePrefix)
	if !found {
		return "", "", false
	}
	header, content, hasContent := strings.Cut(rest, contentFieldMarker)
	if !hasContent {
		return "", "", false
	}
	for field := range strings.FieldsSeq(header) {
		if value, matched := strings.CutPrefix(field, senderFieldPrefix); matched && value != "" {
			sender = value
			break
		}
	}
	body = content
	if sender == "" || strings.TrimSpace(body) == "" {
		return "", "", false
	}
	return sender, body, true
}

// classifyTaskCompletionNotice determines whether a background task notice reports completion and failure.
func classifyTaskCompletionNotice(body string) (closed, failed bool) {
	firstLine, _, _ := strings.Cut(body, "\n")
	firstLine = strings.TrimSpace(firstLine)
	lowerFirst := strings.ToLower(firstLine)
	if !strings.HasPrefix(lowerFirst, "task id ") {
		return false, false
	}
	terminalTokens := []string{
		"finished", "failed", "timed out", "stopped", "killed",
		"cancel", "completed", "terminated", "exited",
	}
	isTerminal := false
	for _, token := range terminalTokens {
		if strings.Contains(lowerFirst, token) {
			isTerminal = true
			break
		}
	}
	if !isTerminal {
		return false, false
	}
	const captureGroups = 2
	if match := exitCodePattern.FindStringSubmatch(body); len(match) == captureGroups && match[1] != "0" {
		return true, true
	}
	if strings.Contains(lowerFirst, "failed") || strings.Contains(lowerFirst, "timed out") ||
		strings.Contains(lowerFirst, "error") {
		return true, true
	}
	return true, false
}

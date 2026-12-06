package observation

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/transcript"
)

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
	systemMessageOpenTag  = "<SYSTEM_MESSAGE>"
	systemMessageCloseTag = "</SYSTEM_MESSAGE>"
	messageEnvelopePrefix = "[Message]"
	senderFieldPrefix     = "sender="
	contentFieldMarker    = "content="
	backgroundSettledNote = "Tool remained in background when the turn settled."
)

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
	ToolID     string `json:"tool_id"`
	Tool       string `json:"tool"`
	StepIndex  *int64 `json:"step_index,omitempty"`
	KillTaskID string `json:"kill_task_id,omitempty"`
}

// backgroundTask links an active Antigravity background task_id to its emitted synthetic tool_id.
type backgroundTask struct {
	TaskID string `json:"task_id"`
	ToolID string `json:"tool_id"`
}

// closingBackgroundProgress builds settlement-only ToolResult entries for still-open backgrounded calls.
func (c *checkpoint) closingBackgroundProgress() []state.Progress {
	if len(c.BackgroundTasks) == 0 {
		return nil
	}
	entries := make([]state.Progress, 0, len(c.BackgroundTasks))
	for _, task := range c.BackgroundTasks {
		entries = append(entries, state.Progress{
			Kind:    state.ToolResult,
			Text:    backgroundSettledNote,
			Tool:    "",
			ToolID:  task.ToolID,
			Subject: "",
			Args:    nil,
			Failed:  false,
		})
	}
	return entries
}

// applyGeneric pairs a GENERIC tool record by step index (falling back only when step_index is absent).
func (c *checkpoint) applyGeneric(r transcript.RecordBody, progress *[]state.Progress) {
	if !isHandledGenericStatus(r.Status) || len(c.PendingCalls) == 0 {
		return
	}
	idx := c.matchPendingCall(r.StepIndex)
	if idx < 0 {
		return
	}
	matched := c.PendingCalls[idx]
	c.PendingCalls = slices.Delete(c.PendingCalls, idx, idx+1)

	switch r.Status {
	case statusDone:
		*progress = append(*progress, state.Progress{
			Kind:    state.ToolResult,
			Text:    transcript.DiagnosticText(r.Error),
			Tool:    "",
			ToolID:  matched.ToolID,
			Subject: "",
			Args:    nil,
			Failed:  false,
		})
		if matched.KillTaskID != "" {
			c.resolveBackgroundTask(matched.KillTaskID, false, "", progress)
		}
	case statusRunning:
		taskID := extractBackgroundTaskID(transcript.DiagnosticText(r.Content), r.StepIndex, matched.ToolID)
		c.BackgroundTasks = append(c.BackgroundTasks, backgroundTask{
			TaskID: taskID,
			ToolID: matched.ToolID,
		})
	default:
		detail := transcript.DiagnosticText(r.Error)
		if detail == "" {
			detail = r.Status
		}
		*progress = append(*progress, state.Progress{
			Kind:    state.ToolResult,
			Text:    detail,
			Tool:    "",
			ToolID:  matched.ToolID,
			Subject: "",
			Args:    nil,
			Failed:  true,
		})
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
func (c *checkpoint) applySystemMessage(r transcript.RecordBody, progress *[]state.Progress) {
	if len(c.BackgroundTasks) == 0 {
		return
	}
	sender, body, ok := parseSystemMessageEnvelope(transcript.DiagnosticText(r.Content))
	if !ok {
		return
	}
	if sender == systemSenderName && bulkTasksStoppedPattern.MatchString(body) {
		for _, task := range c.BackgroundTasks {
			*progress = append(*progress, state.Progress{
				Kind:    state.ToolResult,
				Text:    "",
				Tool:    "",
				ToolID:  task.ToolID,
				Subject: "",
				Args:    nil,
				Failed:  false,
			})
		}
		c.BackgroundTasks = nil
		return
	}
	closed, failed, text := classifyTaskCompletionNotice(body)
	if !closed {
		return
	}
	c.resolveBackgroundTask(sender, failed, text, progress)
}

// resolveBackgroundTask removes a tracked background task by exact ID or "/<target>" suffix and emits ToolResult.
func (c *checkpoint) resolveBackgroundTask(target string, failed bool, text string, progress *[]state.Progress) {
	for i := range c.BackgroundTasks {
		task := c.BackgroundTasks[i]
		if task.TaskID == target || strings.HasSuffix(task.TaskID, "/"+target) {
			c.BackgroundTasks = slices.Delete(c.BackgroundTasks, i, i+1)
			*progress = append(*progress, state.Progress{
				Kind:    state.ToolResult,
				Text:    text,
				Tool:    "",
				ToolID:  task.ToolID,
				Subject: "",
				Args:    nil,
				Failed:  failed,
			})
			return
		}
	}
}

// parseSystemMessageEnvelope unwraps optional <SYSTEM_MESSAGE> tags and extracts sender and content body.
func parseSystemMessageEnvelope(raw string) (sender, body string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, systemMessageOpenTag)
	trimmed = strings.TrimSuffix(trimmed, systemMessageCloseTag)
	trimmed = strings.TrimSpace(trimmed)

	_, rest, found := strings.Cut(trimmed, messageEnvelopePrefix)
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
	body = strings.TrimSpace(content)
	if sender == "" || body == "" {
		return "", "", false
	}
	return sender, body, true
}

// classifyTaskCompletionNotice determines whether a background task notice reports completion and failure.
func classifyTaskCompletionNotice(body string) (closed, failed bool, text string) {
	firstLine, _, _ := strings.Cut(body, "\n")
	firstLine = strings.TrimSpace(firstLine)
	lowerFirst := strings.ToLower(firstLine)
	if !strings.HasPrefix(lowerFirst, "task id ") {
		return false, false, ""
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
		return false, false, ""
	}
	const captureGroups = 2
	if match := exitCodePattern.FindStringSubmatch(body); len(match) == captureGroups && match[1] != "0" {
		return true, true, "Command exited with code " + match[1]
	}
	if strings.Contains(lowerFirst, "failed") || strings.Contains(lowerFirst, "timed out") ||
		strings.Contains(lowerFirst, "error") {
		return true, true, firstLine
	}
	return true, false, ""
}

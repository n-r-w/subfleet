package settlement

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Pi background command receipt and completion vocabulary.
const (
	customMessageType      = "custom_message"
	backgroundResultType   = "background-task-result"
	backgroundCompleted    = "completed"
	backgroundOrphanPrefix = "background:"
	backgroundDefaultTool  = "bash"
	backgroundNoOutput     = "(no output)"
)

// backgroundTask correlates a native task to the original tool invocation and delegated prompt.
type backgroundTask struct {
	toolCallID string // Original Pi tool call ID.
	server     string // Original canonical MCP server, when known.
	tool       string // Original tool name.
	priorTurns int64  // Delegated steering boundaries since launch.
}

// backgroundReceipt selects the launch identifiers from structuredContent.
type backgroundReceipt struct {
	Backgrounded bool   `json:"backgrounded"` // Whether the result is a launch receipt.
	TaskID       string `json:"task_id"`      // Native ID used by completion entries.
}

// decodeBackgroundID reports a native task ID only for a well-formed launch receipt.
func decodeBackgroundID(raw jsontext.Value) string {
	if raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var receipt backgroundReceipt
	if json.Unmarshal(raw, &receipt) != nil || !receipt.Backgrounded {
		return ""
	}
	return receipt.TaskID
}

// backgroundEntry selects the custom session entry and its display fallback.
type backgroundEntry struct {
	Type       string                  `json:"type"`       // Native session entry kind.
	CustomType string                  `json:"customType"` // Extension-specific entry kind.
	Details    backgroundResultDetails `json:"details"`    // Native completion metadata.
	Content    jsontext.Value          `json:"content"`    // Text or text blocks for older completion producers.
}

// output selects command output without replacing the retained wire evidence.
func (e backgroundEntry) output() string {
	summary := ""
	if e.Details.Summary != nil {
		summary = *e.Details.Summary
	}
	if text := cmp.Or(summary, e.Details.Error); text != "" {
		return text
	}
	if e.Details.Summary != nil {
		return backgroundNoOutput
	}
	var content string
	if e.Content.Kind() == jsontext.KindString {
		if json.Unmarshal(e.Content, &content) != nil {
			return backgroundNoOutput
		}
	} else {
		content = toolContentText(e.Content)
	}
	return cmp.Or(content, backgroundNoOutput)
}

// backgroundResultDetails contains the command identity and terminal outcome.
type backgroundResultDetails struct {
	TaskID   string  `json:"taskId"`   // Native ID matching a prior receipt.
	ToolName string  `json:"toolName"` // Name supplied when no prior receipt is available.
	Status   string  `json:"status"`   // Terminal command status, independent of the model run.
	Summary  *string `json:"summary"`  // Output summary; an explicit empty string means no output.
	Error    string  `json:"error"`    // Failure detail when no non-empty summary is available.
}

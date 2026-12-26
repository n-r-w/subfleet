// Package framing implements Pi's LF-JSONL wire framing and raw RPC record types.
package framing

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"time"
)

const (
	// CommandPrompt submits a turn or steers a streaming one.
	CommandPrompt = "prompt"
	// CommandCompact rewrites context in place without submitting input.
	CommandCompact = "compact"
	// CommandGetCommands lists invocation names available in the running process.
	CommandGetCommands = "get_commands"
	// CommandGetState queries the loaded conversation without sending input.
	CommandGetState = "get_state"
	// RoleAssistant identifies model-generated messages.
	RoleAssistant = "assistant"
	// ReasonAborted marks a provider-reported interruption.
	ReasonAborted = "aborted"
	reasonError   = "error" // Unsuccessful native completion.
	// CommandAbort interrupts the current Pi run.
	CommandAbort = "abort"
	// BehaviorSteer lets Pi queue a follow-up at its steering boundary.
	BehaviorSteer = "steer"
	// EventResponse acknowledges a command by ID.
	EventResponse = "response"
	// EventQueueUpdate tracks the native steering and follow-up queues.
	EventQueueUpdate = "queue_update"
	// EventMessageStart identifies the delivery boundary.
	EventMessageStart = "message_start"
	// EventMessageEnd exposes a complete assistant or tool message.
	EventMessageEnd = "message_end"
	// EventExtensionError reports an extension failure.
	EventExtensionError = "extension_error"
	// EventUI carries extension notifications and interactive requests.
	EventUI = "extension_ui_request"
	// EventMessageUpdate carries a partial assistant response.
	EventMessageUpdate = "message_update"
	// EventToolStart marks the start of a tool invocation.
	EventToolStart = "tool_execution_start"
	// EventToolUpdate carries a partial tool result.
	EventToolUpdate = "tool_execution_update"
	// EventToolEnd carries the final tool result.
	EventToolEnd = "tool_execution_end"
	// EventEntryAppended reports a committed native session entry.
	EventEntryAppended = "entry_appended"
	// EventCompactionEnd reports the outcome of a context rewrite.
	EventCompactionEnd = "compaction_end"
	// EventSettled denotes the terminal outcome.
	EventSettled = "agent_settled"
	// ExtensionCommandEvent identifies a command handler failure.
	ExtensionCommandEvent = "command"
	// DispositionStarted denotes a newly started native run.
	DispositionStarted = "started"
	// DispositionQueued means Pi queued input on an existing run.
	DispositionQueued = "queued"
	// DispositionHandled means Pi did not start or queue work.
	DispositionHandled = "handled"
	// AckTimeout bounds writes and acknowledgment waits.
	AckTimeout = 30 * time.Second
	// MaxFrameBytes bounds memory for one incoming JSONL record.
	MaxFrameBytes = 16 * 1024 * 1024
)

// Command is one correlated JSONL request sent to Pi.
type Command struct {
	Type              string  `json:"type"`                        // RPC command name.
	ID                string  `json:"id"`                          // Correlation ID matched by response frames.
	Message           *string `json:"message,omitzero"`            // Prompt or command text; nil for non-prompt RPCs.
	Images            []Image `json:"images,omitempty"`            // Optional base64-encoded image attachments.
	Provider          string  `json:"provider,omitempty"`          // Model provider identifier for selection changes.
	ModelID           string  `json:"modelId,omitempty"`           // Model identifier for selection changes.
	Level             string  `json:"level,omitempty"`             // Thinking level for selection changes.
	StreamingBehavior string  `json:"streamingBehavior,omitempty"` // Queueing behavior when a turn is already active.
}

// Image is a Pi image block; JSON encodes the raw bytes as base64.
type Image struct {
	Type string `json:"type"`     // Content block kind ("image").
	MIME string `json:"mimeType"` // Media type of the encoded image bytes.
	Data []byte `json:"data"`     // Raw image bytes serialized as base64.
}

// AssistantUpdate carries an incremental text or reasoning block.
type AssistantUpdate struct {
	Type  string `json:"type"`  // Delta kind (text or thinking).
	Delta string `json:"delta"` // Incremental chunk text.
}

// FailedAssistant reports an interruption or unsuccessful model response.
func FailedAssistant(reason string) bool { return reason == reasonError || reason == ReasonAborted }

// Envelope selects a single protocol record without decoding unrelated payloads.
type Envelope struct {
	Type          string          `json:"type"`                  // Wire record kind.
	ID            string          `json:"id"`                    // Correlation ID on response frames.
	Message       jsontext.Value  `json:"message"`               // Raw message payload for start/end events.
	Aborted       *bool           `json:"aborted"`               // Abort flag on settlement and compaction.
	ExtensionPath string          `json:"extensionPath"`         // Originating extension or command scope on errors.
	Event         string          `json:"event"`                 // Failing extension lifecycle event name.
	Error         string          `json:"error"`                 // Error detail reported by an extension failure.
	Steering      []string        `json:"steering"`              // Pending steering queue snapshot.
	FollowUp      []string        `json:"followUp"`              // Pending follow-up queue snapshot.
	Method        string          `json:"method"`                // UI request method name.
	NotifyType    string          `json:"notifyType"`            // Notification severity (info, warning, error).
	Update        AssistantUpdate `json:"assistantMessageEvent"` // Partial assistant delta payload.
	ToolCallID    string          `json:"toolCallId"`            // Tool call identifier for execution events.
	ToolName      string          `json:"toolName"`              // Invoked tool name for execution events.
	Args          jsontext.Value  `json:"args"`                  // Tool arguments on execution start.
	Result        jsontext.Value  `json:"result"`                // Tool or compaction result JSON.
	Entry         jsontext.Value  `json:"entry,omitempty"`       // Raw committed native session entry.
	IsError       bool            `json:"isError"`               // Whether the tool execution ended in error.
}

// Acknowledgment keeps missing success distinct from an explicit refusal.
type Acknowledgment struct {
	Command *string      `json:"command"` // Echoed command name when present.
	Success *bool        `json:"success"` // Explicit success boolean; nil if malformed/omitted.
	Error   string       `json:"error"`   // Backend error text accompanying a refusal or failure.
	Data    ResponseData `json:"data"`    // Structured acknowledgment payload.
}

// ResponseData holds Pi's reported delivery disposition.
type ResponseData struct {
	Disposition string `json:"disposition"` // Whether input started, queued, or was handled directly.
}

// NewScanner returns a line scanner bounded to Pi's maximum JSONL frame size.
func NewScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, MaxFrameBytes)
	return scanner
}

// DecodeEnvelope parses one JSONL record into an Envelope.
func DecodeEnvelope(line []byte) (Envelope, bool) {
	var record Envelope
	if err := json.Unmarshal(line, &record); err != nil {
		return Envelope{}, false
	}
	return record, true
}

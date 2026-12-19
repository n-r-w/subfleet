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
	// CommandGetCommands lists invocation names available in the running process.
	CommandGetCommands = "get_commands"
	// CommandGetState queries the loaded conversation without sending input.
	CommandGetState = "get_state"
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
	Type              string  `json:"type"`
	ID                string  `json:"id"`
	Message           *string `json:"message,omitzero"`
	Images            []Image `json:"images,omitempty"`
	Provider          string  `json:"provider,omitempty"`
	ModelID           string  `json:"modelId,omitempty"`
	Level             string  `json:"level,omitempty"`
	StreamingBehavior string  `json:"streamingBehavior,omitempty"`
}

// Image is a Pi image block; JSON encodes the raw bytes as base64.
type Image struct {
	Type string `json:"type"`
	MIME string `json:"mimeType"`
	Data []byte `json:"data"`
}

// AssistantUpdate carries an incremental text or reasoning block.
type AssistantUpdate struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
}

// Envelope selects a single protocol record without decoding unrelated payloads.
type Envelope struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	Message       jsontext.Value  `json:"message"`
	Aborted       *bool           `json:"aborted"`
	ExtensionPath string          `json:"extensionPath"`
	Event         string          `json:"event"`
	Error         string          `json:"error"`
	Steering      []string        `json:"steering"`
	FollowUp      []string        `json:"followUp"`
	Method        string          `json:"method"`
	NotifyType    string          `json:"notifyType"`
	Update        AssistantUpdate `json:"assistantMessageEvent"`
	ToolCallID    string          `json:"toolCallId"`
	ToolName      string          `json:"toolName"`
	Result        jsontext.Value  `json:"result"`
	PartialResult jsontext.Value  `json:"partialResult"`
	IsError       bool            `json:"isError"`
}

// Acknowledgment keeps missing success distinct from an explicit refusal.
type Acknowledgment struct {
	Command *string      `json:"command"`
	Success *bool        `json:"success"`
	Error   string       `json:"error"`
	Data    ResponseData `json:"data"`
}

// ResponseData holds Pi's reported delivery disposition.
type ResponseData struct {
	Disposition string `json:"disposition"`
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

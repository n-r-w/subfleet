// Package framing owns LF-delimited JSON-RPC wire types and constants for Codex.
package framing

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

const (
	// Initialize begins app-server negotiation.
	Initialize = "initialize"
	// Initialized confirms negotiation.
	Initialized = "initialized"
	// ThreadStart acquires a new conversation.
	ThreadStart = "thread/start"
	// ThreadResume reopens a saved conversation.
	ThreadResume = "thread/resume"
	// ThreadCompactStart begins a native context rewrite on an acquired thread.
	ThreadCompactStart = "thread/compact/start"
	// TurnStart submits to an idle conversation.
	TurnStart = "turn/start"
	// TurnSteer submits to the identified active turn.
	TurnSteer = "turn/steer"
	// TurnInterrupt requests cancellation of the identified turn.
	TurnInterrupt = "turn/interrupt"
	// AgentDelta appends text to a single live assistant item.
	AgentDelta = "item/agentMessage/delta"
	// ReasoningSummaryDelta appends reasoning summary text to a live reasoning item.
	ReasoningSummaryDelta = "item/reasoning/summaryTextDelta"
	// ReasoningTextDelta appends raw reasoning text to a live reasoning item.
	ReasoningTextDelta = "item/reasoning/textDelta"
	// ItemStarted reports native tool execution beginning.
	ItemStarted = "item/started"
	// ItemCompleted reports completed assistant and tool output.
	ItemCompleted = "item/completed"
	// TurnStarted identifies a newly executing turn.
	TurnStarted = "turn/started"
	// TurnCompleted carries the authoritative native terminal result.
	TurnCompleted = "turn/completed"
	// TurnDiagnostic reports a turn fault that may be retried.
	TurnDiagnostic = "error"
	// AccountRead queries the active Codex authentication state.
	AccountRead = "account/read"
	// RateLimitsRead queries current Codex subscription rate limits.
	RateLimitsRead = "account/rateLimits/read"
	// RateLimitsUpdated reports an updated Codex rate limit snapshot.
	RateLimitsUpdated = "account/rateLimits/updated"
)

const (
	// MethodNotFound is the JSON-RPC code for an unsupported method.
	MethodNotFound = -32601
	// RPCVersion identifies JSON-RPC envelopes.
	RPCVersion = "2.0"
	// RPCTimeout bounds native operations independently of MCP wait.
	RPCTimeout = 30 * time.Second
	// RPCVersionKey names the protocol version in JSON-RPC envelopes.
	RPCVersionKey = "jsonrpc"
	// RPCMethodKey names the method in JSON-RPC envelopes.
	RPCMethodKey = "method"
	// NativeThreadKey names a Codex request's thread identity.
	NativeThreadKey = "threadId"
	// NativeTypeKey discriminates Codex payload variants.
	NativeTypeKey = "type"
)

// Envelope distinguishes notifications, responses and server requests without losing their JSON data.
type Envelope struct {
	// Version is the JSON-RPC version field when present on the wire.
	Version string `json:"jsonrpc"`
	// ID is the raw correlation identifier for requests and responses.
	ID jsontext.Value `json:"id"`
	// Method names the notification or server-initiated request method.
	Method string `json:"method"`
	// Params holds the raw JSON parameters of a notification or request.
	Params jsontext.Value `json:"params"`
	// Result holds the raw JSON result object of a successful response.
	Result jsontext.Value `json:"result"`
	// Error holds the raw JSON error object of a failed response.
	Error jsontext.Value `json:"error"`
}

// RPCError preserves the native message, code and optional error data.
type RPCError struct {
	// Code is the JSON-RPC error code reported by the peer.
	Code *int `json:"code"`
	// Message is the peer's human-readable error message.
	Message string `json:"message"`
	// Data holds optional structured error details from the peer.
	Data jsontext.Value `json:"data"`
}

// Error returns the original RPC diagnosis and its structured details.
func (e RPCError) Error() string {
	msg := e.Message
	if len(e.Data) != 0 && e.Data.Kind() != 'n' {
		msg += "\n" + string(e.Data)
	}
	const rpcErrorFormat = "JSON-RPC error %d: %s"
	return fmt.Sprintf(rpcErrorFormat, *e.Code, msg)
}

// Response validates a correlated reply before distinguishing refusal from uncertain delivery.
func (e Envelope) Response(method string) (jsontext.Value, error) {
	if len(e.Error) != 0 && e.Error.Kind() != 'n' {
		var complaint RPCError
		if err := json.Unmarshal(e.Error, &complaint); err != nil {
			return nil, fmt.Errorf("invalid Codex %s error %s: %w", method, e.Error, err)
		}
		if complaint.Code == nil || complaint.Message == "" || len(e.Result) != 0 {
			return nil, fmt.Errorf("invalid Codex %s error: %s", method, e.Error)
		}
		return nil, fmt.Errorf("request Codex %s: %w", method, complaint)
	}
	if e.Result.Kind() != '{' {
		return nil, fmt.Errorf("invalid Codex %s result: expected an object, got %q", method, e.Result)
	}
	return e.Result, nil
}

// NativeIdentity represents the thread or turn in an acquisition or start response.
type NativeIdentity struct {
	// ID is the native identifier assigned by Codex.
	ID string `json:"id"`
}

// Notification includes the fields used for turn attribution and normalization.
type Notification struct {
	// ThreadID identifies the thread emitting the notification.
	ThreadID string `json:"threadId"`
	// TurnID identifies the turn associated with item or error notifications.
	TurnID string `json:"turnId"`
	// Item holds the raw JSON payload for item lifecycle notifications.
	Item jsontext.Value `json:"item"`
	// Turn carries the terminal snapshot for turn/completed notifications.
	Turn NativeTurn `json:"turn"`
	// Error carries diagnostic details for error notifications.
	Error TurnError `json:"error"`
	// WillRetry reports whether Codex intends to retry after a diagnostic error.
	WillRetry bool `json:"willRetry"`
}

// Native turn statuses shared by observation and submission.
const (
	TurnStatusCompleted   = "completed"   // The native turn succeeded.
	TurnStatusInterrupted = "interrupted" // The native turn was interrupted.
	TurnStatusFailed      = "failed"      // The native turn failed.
)

// NativeTurn describes the relevant fields of a terminal turn snapshot.
type NativeTurn struct {
	// ID is the native turn identifier.
	ID string `json:"id"`
	// Status is the terminal turn outcome such as completed, interrupted, or failed.
	Status string `json:"status"`
	// Error holds any terminal failure or interruption details.
	Error TurnError `json:"error"`
	// Items holds raw JSON items included in the terminal snapshot.
	Items []jsontext.Value `json:"items"`
	// ItemsView reports whether Items were loaded in this snapshot.
	ItemsView string `json:"itemsView"`
}

// TurnError preserves Codex's original terminal or diagnostic text.
type TurnError struct {
	// Message is the primary native error summary.
	Message string `json:"message"`
	// Details holds supplemental native error text when supplied.
	Details string `json:"additionalDetails"`
	// Info holds the raw structured codexErrorInfo value when supplied.
	Info jsontext.Value `json:"codexErrorInfo"`
}

// Text returns the original nonempty text fields and the optional native error variant.
func (e TurnError) Text() string {
	var parts []string
	for _, part := range []string{e.Message, e.Details} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(e.Info) != 0 && e.Info.Kind() != jsontext.KindNull {
		const label = "codexErrorInfo: "
		parts = append(parts, label+string(e.Info))
	}
	return strings.Join(parts, "\n")
}

// DecodeNotification accepts a native payload without treating unrelated protocol traffic as a turn fault.
func DecodeNotification(raw jsontext.Value) (Notification, bool) {
	var n Notification
	decoded := json.Unmarshal(raw, &n) == nil
	return n, decoded
}

// ScanEnvelopes reads LF-delimited JSON-RPC envelopes from r and forwards valid frames until EOF, error, or cancel.
func ScanEnvelopes(ctx context.Context, r io.Reader, frames chan<- Envelope) error {
	for line, readErr := range common.StdoutLines(r) {
		if readErr != nil {
			return readErr
		}
		var frame Envelope
		if err := json.Unmarshal(line, &frame); err != nil || (frame.Version != "" && frame.Version != RPCVersion) {
			continue
		}
		select {
		case frames <- frame:
		case <-ctx.Done():
			return nil
		}
	}
	return nil
}

// Package framing owns LF-delimited JSON-RPC wire types and constants for Codex.
package framing

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"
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
	// TurnStart submits to an idle conversation.
	TurnStart = "turn/start"
	// TurnSteer submits to the identified active turn.
	TurnSteer = "turn/steer"
	// TurnInterrupt requests cancellation of the identified turn.
	TurnInterrupt = "turn/interrupt"
	// AgentDelta appends text to a single live assistant item.
	AgentDelta = "item/agentMessage/delta"
	// ItemStarted reports native tool execution beginning.
	ItemStarted = "item/started"
	// ItemCompleted reports completed assistant and tool output.
	ItemCompleted = "item/completed"
	// TurnCompleted carries the authoritative native terminal result.
	TurnCompleted = "turn/completed"
	// TurnDiagnostic reports a turn fault that may be retried.
	TurnDiagnostic = "error"
)

const (
	// MethodNotFound is the JSON-RPC code for an unsupported method.
	MethodNotFound = -32601
	// RPCVersion identifies JSON-RPC envelopes.
	RPCVersion = "2.0"
	// RPCTimeout bounds native operations independently of MCP wait.
	RPCTimeout = 30 * time.Second
	// MaxRPCFrame bounds one incoming JSON line.
	MaxRPCFrame = 16 << 20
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
	Version string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Method  string         `json:"method"`
	Params  jsontext.Value `json:"params"`
	Result  jsontext.Value `json:"result"`
	Error   jsontext.Value `json:"error"`
}

// RPCError preserves the native message, code and optional error data.
type RPCError struct {
	Code    *int           `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data"`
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
	ID string `json:"id"`
}

// Notification includes the fields used for turn attribution and normalization.
type Notification struct {
	ThreadID  string         `json:"threadId"`
	TurnID    string         `json:"turnId"`
	Item      jsontext.Value `json:"item"`
	Turn      NativeTurn     `json:"turn"`
	Error     TurnError      `json:"error"`
	WillRetry bool           `json:"willRetry"`
}

// NativeTurn describes the relevant fields of a terminal turn snapshot.
type NativeTurn struct {
	ID        string           `json:"id"`
	Status    string           `json:"status"`
	Error     TurnError        `json:"error"`
	Items     []jsontext.Value `json:"items"`
	ItemsView string           `json:"itemsView"`
}

// TurnError preserves Codex's original terminal or diagnostic text.
type TurnError struct {
	Message string         `json:"message"`
	Details string         `json:"additionalDetails"`
	Info    jsontext.Value `json:"codexErrorInfo"`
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

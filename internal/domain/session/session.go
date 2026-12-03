// Package session defines durable turn state and normalized history.
package session

import "github.com/samber/mo"

// Status describes the current session lifecycle.
type Status string

// Session lifecycle states exposed by the first-turn runtime.
const (
	Starting Status = "starting" // Starting has not committed an acknowledgment.
	Running  Status = "running"  // Running has an accepted turn.
	Idle     Status = "idle"     // Idle has settled its turn.
	Error    Status = "error"    // Error cannot safely continue on its current handle.
)

// Outcome describes the result of a settled turn.
type Outcome string

// Terminal outcomes for an initial turn.
const (
	Completed Outcome = "completed" // Completed has a response, possibly empty.
	Failed    Outcome = "failed"    // Failed has the original failure facts.
)

// CodePromptHandled classifies input handled by the backend outside a managed turn.
const CodePromptHandled = "prompt_handled"

// FailureError preserves a machine-readable cause and delivery uncertainty.
type FailureError struct {
	Code           string
	Message        string
	Uncertain      bool
	MayHaveEffects bool
}

// Error returns the preserved failure text.
func (f FailureError) Error() string { return f.Message }

// View is a committed session summary or its live write-fault replacement.
type View struct {
	ID          string
	LocalID     string
	Agent       string
	Description string
	Status      Status
	LastSeq     int64
	Outcome     mo.Option[Outcome]
	Response    mo.Option[string]
	Failure     mo.Option[FailureError]
}

// EventKind identifies a normalized history entry.
type EventKind string

// History event kinds stored at each publication boundary.
const (
	SessionCreated EventKind = "session_created"       // SessionCreated records reservation.
	BackendBound   EventKind = "backend_session_bound" // BackendBound records the native identity.
	InputSent      EventKind = "input_sent"            // InputSent records an attempted input.
	TurnAccepted   EventKind = "turn_accepted"         // TurnAccepted records acknowledgment and prompt.
	Output         EventKind = "output"                // Output records backend progress.
	TurnFinished   EventKind = "turn_finished"         // TurnFinished records the terminal outcome.
	ProcessExited  EventKind = "process_exit"          // ProcessExited records exit after settlement.
)

// OutputKind describes the content of a progress record.
type OutputKind string

// Recognized normalized output kinds.
const (
	Text       OutputKind = "text"        // Text is assistant text.
	Thinking   OutputKind = "thinking"    // Thinking is assistant reasoning.
	ToolCall   OutputKind = "tool_call"   // ToolCall identifies an invoked tool.
	ToolResult OutputKind = "tool_result" // ToolResult is content returned by a tool.
	Diagnostic OutputKind = "diagnostic"  // Diagnostic preserves a backend failure observation.
)

// Progress represents a single normalized backend output record.
type Progress struct {
	Kind   OutputKind
	Text   string
	Tool   string
	ToolID string
	Failed bool
}

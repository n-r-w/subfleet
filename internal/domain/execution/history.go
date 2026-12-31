package execution

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// AttachHint names a verified local tmux endpoint and pane while its handle is attached.
type AttachHint struct {
	// SocketPath is the local tmux Unix socket path for the attached session.
	SocketPath string
	// PaneID is the tmux pane identifier backing the session handle.
	PaneID string
}

// HistoryEvent is one durable sequence entry with the facts recorded for that event.
type HistoryEvent struct {
	// SessionID is the global identifier of the session owning this entry.
	SessionID string
	// Seq is the monotonically increasing history sequence number within the session.
	Seq int64
	// PromptNumber identifies the prompt this event belongs to.
	PromptNumber int64
	// Kind classifies the recorded history event.
	Kind EventKind
	// CreatedAt is the timestamp when the event was recorded.
	CreatedAt time.Time
	// Facts carries the structured payload recorded for Kind.
	Facts HistoryFacts
}

// HistoryFacts holds the recorded values of one history entry, including explicitly recorded zero values.
type HistoryFacts struct {
	// StoppedBy identifies the requester that initiated a stop.
	StoppedBy mo.Option[string]
	// BackendID holds the native session or thread identifier reported by the driver.
	BackendID mo.Option[string]
	// Prompt holds the accepted prompt text.
	Prompt mo.Option[string]
	// OutputKind classifies an output progress entry.
	OutputKind mo.Option[OutputKind]
	// Text holds textual output or diagnostic content.
	Text mo.Option[string]
	// ToolName holds the name of an invoked tool.
	ToolName mo.Option[string]
	// ToolServer holds the canonical MCP server when recorded.
	ToolServer mo.Option[string]
	// ToolOutput holds the normalized payload separately from raw Text.
	ToolOutput mo.Option[string]
	// ToolCallID holds the driver-reported correlation ID for a tool call.
	ToolCallID mo.Option[string]
	// ToolSubject holds a concise target or summary for the tool call.
	ToolSubject mo.Option[string]
	ToolArgs    map[string]any // ToolArgs is nil when no argument object was recorded.
	// ToolBackground marks an observation that moved a running tool to the background.
	ToolBackground mo.Option[bool]
	// NestedTools records child observations under the parent tool ID.
	NestedTools NestedTools
	// Failed reports whether the tool call or operation failed.
	Failed mo.Option[bool]
	// Outcome holds the terminal outcome recorded on turn completion.
	Outcome mo.Option[Outcome]
	// Response holds the assistant's final response text on completion.
	Response mo.Option[string]
	// Failure holds the structured failure record when an error occurred.
	Failure mo.Option[HistoryFailure]
	// Detail holds supplemental lifecycle detail text.
	Detail mo.Option[string]
	// PaneScreen holds captured terminal screen text when available.
	PaneScreen mo.Option[string]
	// HandlerID identifies the driver handler bound to the launch.
	HandlerID mo.Option[string]
	// InstalledVersion holds the detected backend CLI version string.
	InstalledVersion mo.Option[string]
	// Workflow holds the structured workflow lifecycle event payload.
	Workflow mo.Option[workflow.Event]
}

// HistoryFailure is the original failure and the classification recorded with it.
type HistoryFailure struct {
	// Code is the machine-readable failure classification code.
	Code string
	// Message preserves the original failure diagnostic text.
	Message string
	// Uncertain reports whether delivery crossed its barrier without confirmation.
	Uncertain bool
	// MayHaveEffects reports whether an unconfirmed input may have caused side effects.
	MayHaveEffects mo.Option[bool]
}

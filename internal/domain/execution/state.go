// Package execution defines conversation state, turn transitions and normalized history.
package execution

import "github.com/samber/mo"

// Status describes the current session lifecycle.
type Status string

// Session lifecycle states exposed by the runtime.
const (
	Starting  Status = "starting"  // Starting has not committed an acknowledgment.
	Running   Status = "running"   // Running has an accepted turn.
	Idle      Status = "idle"      // Idle has settled its turn and still owns a handle.
	Suspended Status = "suspended" // Suspended can continue with its saved conversation.
	Error     Status = "error"     // Error cannot safely continue on its current handle.
)

// Outcome describes the result of a settled turn.
type Outcome string

// Terminal outcomes for a turn.
const (
	Completed Outcome = "completed" // Completed has a response, possibly empty.
	Failed    Outcome = "failed"    // Failed has the original failure facts.
	Stopped   Outcome = "stopped"   // Stopped was explicitly interrupted without a terminal answer.
)

// CodePromptHandled classifies input handled by the backend outside a managed turn.
const CodePromptHandled = "prompt_handled"

// FailureError classifies a failure without replacing its original cause or delivery facts.
type FailureError struct {
	// Code is the machine-readable failure classification code.
	Code string
	// Cause preserves the original underlying error.
	Cause error
	// Uncertain reports whether delivery crossed its barrier without acknowledgment.
	Uncertain bool
	// MayHaveEffects reports whether a failed submission may still have taken effect.
	MayHaveEffects bool
}

// Error returns the preserved failure text.
func (f FailureError) Error() string { return f.Cause.Error() }

// Unwrap exposes the original failure to internal callers.
func (f FailureError) Unwrap() error { return f.Cause }

// Version fences writes and live faults by both committed revision and conversation-local attempt.
type Version struct {
	// Revision increments on every committed state update.
	Revision int64
	// AttemptID identifies the conversation-local input attempt.
	AttemptID int64
}

// State is the current conversation and its most recent turn, independent of ownership.
type State struct {
	// StoppedBy records who stopped the settled turn; CandidateStop fences an in-flight candidate.
	StoppedBy, CandidateStop mo.Option[string]
	// ID is the global session identifier.
	ID string
	// Status is the current lifecycle status.
	Status Status
	// Version fences state updates and faults by revision and attempt ID.
	Version Version
	Attempt Attempt // Latest admission, independent of the current turn's result.
	LastSeq int64   // History cursor; workflow entries can advance it independently.
	// HasRuntime reports whether the session currently holds a live runtime resource.
	HasRuntime bool
	// Outcome holds the terminal outcome of the settled turn.
	Outcome mo.Option[Outcome]
	// Response holds the assistant response text for a completed turn.
	Response mo.Option[string]
	// Failure holds the classified failure when the turn or submission failed.
	Failure mo.Option[FailureError]
	// ContextUsage holds the latest reported context window footprint when available.
	ContextUsage mo.Option[ContextUsage]
	// SessionUsage holds cumulative backend-reported token usage and cost when available.
	SessionUsage mo.Option[SessionUsage]
}

// Reserve initializes a conversation before the first prompt is acknowledged.
func Reserve(id string) State {
	return State{
		ID:            id,
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		Status:        Starting,
		Version: Version{
			Revision:  1,
			AttemptID: 1,
		},
		Attempt:      Preparing,
		LastSeq:      0,
		HasRuntime:   false,
		Outcome:      mo.None[Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[FailureError](),
		ContextUsage: mo.None[ContextUsage](),
		SessionUsage: mo.None[SessionUsage](),
	}
}

// EventKind identifies a normalized history entry.
type EventKind string

// History event kinds stored at each publication boundary.
const (
	SessionCreated   EventKind = "session_created"       // SessionCreated records reservation.
	BackendBound     EventKind = "backend_session_bound" // BackendBound records the native identity.
	InputSent        EventKind = "input_sent"            // InputSent records an attempted input.
	TurnAccepted     EventKind = "turn_accepted"         // TurnAccepted records acknowledgment and prompt.
	Output           EventKind = "output"                // Output records backend progress.
	TurnFinished     EventKind = "turn_finished"         // TurnFinished records the terminal outcome.
	SteeringFailed   EventKind = "steering_failed"       // SteeringFailed settles queued input with unverified delivery.
	InputQueued      EventKind = "input_queued"          // InputQueued records native queue insertion before delivery.
	TurnSteered      EventKind = "turn_steered"          // TurnSteered records input accepted into an active run.
	OrdinaryPosted   EventKind = "ordinary_posted"       // OrdinaryPosted locates an admitted member.
	SteerAdmitted    EventKind = "steer_admitted"        // SteerAdmitted orders accepted corrections before posting.
	SteerPosted      EventKind = "steer_posted"          // SteerPosted gives a resolved correction its visible position.
	OutgoingChange   EventKind = "outgoing_change"       // OutgoingChange references an exception or return.
	ObservationLost  EventKind = "observation_lost"      // ObservationLost records stream loss without proof of exit.
	ProcessExited    EventKind = "process_exit"          // ProcessExited records exit after settlement.
	SessionSuspended EventKind = "session_suspended"     // SessionSuspended records release of the conversation handle.
	SubmissionFailed EventKind = "submission_failed"     // SubmissionFailed records a rejected or uncertain follow-up.
	LaunchBound      EventKind = "launch_bound"          // LaunchBound records the selected handler for continuation.
	RuntimeBound     EventKind = "runtime_bound"         // RuntimeBound records reservation or confirmed creation.
	RuntimeReleased  EventKind = "runtime_released"      // RuntimeReleased records removal of a retained resource.
	CheckpointSaved  EventKind = "checkpoint_saved"      // CheckpointSaved advances observation without new output.
)

// InterruptIntent records a dependent interrupt attempt on the accepted turn.
const InterruptIntent EventKind = "interrupt_intent"

// RuntimeCleanupBlocked records that verifying release is the only blocker to continuation.
const RuntimeCleanupBlocked EventKind = "runtime_cleanup_blocked"

// RuntimeReleaseFailed records why a retained resource remains.
const RuntimeReleaseFailed EventKind = "runtime_release_failed"

// WorkflowEvent records one server-side workflow lifecycle change for this session.
const WorkflowEvent EventKind = "workflow"

// RecordsTurnAcceptance reports whether the event marks input as accepted, including steering.
func (kind EventKind) RecordsTurnAcceptance() bool {
	return kind == TurnAccepted || kind == TurnSteered
}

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
	// Kind classifies the output record.
	Kind OutputKind
	// Text carries assistant text, thinking content, tool output, or diagnostic text.
	Text string
	// Tool is the name of the invoked tool when Kind is ToolCall or ToolResult.
	Tool string
	// ToolServer identifies the canonical MCP server when known.
	ToolServer string
	// ToolOutput contains normalized payload text only when different from raw Text.
	ToolOutput string
	// ToolID is the backend correlation identifier for the tool invocation.
	ToolID string
	// Subject holds a concise target or summary for the tool call.
	Subject string
	Args    map[string]any // Args is nil when the call supplied no argument object.
	// Background marks a running tool call that has moved to the background.
	Background bool
	// NestedTools records child observations under the parent tool ID.
	NestedTools NestedTools
	// Failed reports whether the tool invocation returned an error.
	Failed bool
}

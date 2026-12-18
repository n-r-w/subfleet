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
	Code           string
	Cause          error
	Uncertain      bool
	MayHaveEffects bool
}

// Error returns the preserved failure text.
func (f FailureError) Error() string { return f.Cause.Error() }

// Unwrap exposes the original failure to internal callers.
func (f FailureError) Unwrap() error { return f.Cause }

// Version fences writes and live faults by both committed revision and conversation-local attempt.
type Version struct {
	Revision  int64
	AttemptID int64
}

// State is the current conversation and its most recent turn, independent of ownership.
type State struct {
	StoppedBy, CandidateStop mo.Option[string]
	ID                       string
	Status                   Status
	Version                  Version
	Attempt                  Attempt // Latest admission, independent of the current turn's result.
	LastSeq                  int64   // History cursor; workflow entries can advance it independently.
	HasRuntime               bool
	Outcome                  mo.Option[Outcome]
	Response                 mo.Option[string]
	Failure                  mo.Option[FailureError]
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
		Attempt:    Preparing,
		LastSeq:    0,
		HasRuntime: false,
		Outcome:    mo.None[Outcome](),
		Response:   mo.None[string](),
		Failure:    mo.None[FailureError](),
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
	Kind    OutputKind
	Text    string
	Tool    string
	ToolID  string
	Subject string
	Args    map[string]any // Args is nil when the call supplied no argument object.
	Failed  bool
}

package delegation

import (
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Verified delegation operations, independent of names reported by a driver.
const (
	Start                          = "subagent_start"
	Send                           = "subagent_send"
	Stop                           = "subagent_stop"
	Wait                           = "subagent_wait"
	ToolEffect execution.EventKind = "tool_effect"
)

// AutomaticWait is an internal journal operation, not a public MCP tool name.
const AutomaticWait = "automatic_wait"

// VerifiedTools lists operations with a durable verified call journal.
func VerifiedTools() []string { return []string{Start, Send, Stop, Wait} }

// IsVerifiedTool reports whether the operation is journaled for any verified owner.
func IsVerifiedTool(tool string) bool { return slices.Contains(VerifiedTools(), tool) }

// Action links an invocation to its own committed effect and observation.
// The three positions are independent: an observer can leave before an effect commits.
type Action struct {
	// ID, Owner, and Tool identify the action, its owning task or session, and the delegation tool name.
	ID, Owner, Tool string
	// CallerSessionID holds the invoking child session ID, or None for the external orchestrator.
	CallerSessionID mo.Option[string]
	// CallerAttempt and CallerPrompt identify the caller's active attempt and prompt number when present.
	CallerAttempt, CallerPrompt mo.Option[int64]
	// Invoked is the history sequence position recorded when the call started.
	Invoked int64
	// InvokedAt is the timestamp when the call was invoked.
	InvokedAt time.Time
	// Effect and Returned record the history sequence positions for the committed effect and tool return.
	Effect, Returned mo.Option[int64]
	// ReturnedAt is the timestamp of the tool return, when visible.
	ReturnedAt mo.Option[time.Time]
	// TargetID holds the global ID of the targeted session for start, send, or stop actions.
	TargetID mo.Option[string]
	// TargetLocalID is the caller-visible ID of the resolved target.
	TargetLocalID mo.Option[string]
	// TargetAttempt holds the attempt number assigned to the target operation.
	TargetAttempt mo.Option[int64]
	// TargetPrompt, TargetSeq, and TargetCursor bind an accepted attempt to its transcript position.
	// Only acceptance can bind an attempt to a transcript position. A refused
	// candidate's prompt number can be reused by an unrelated later attempt.
	TargetPrompt, TargetSeq, TargetCursor mo.Option[int64]
	// Targets lists the resolved sessions monitored by a wait action.
	Targets []Target
	// Timeout bounds how long a wait action blocks before returning.
	Timeout time.Duration
	// TimedOut reports whether the wait action expired before its condition was met.
	TimedOut mo.Option[bool]
	// Canceled reports that the caller canceled the action without a failure.
	Canceled bool
	// Diagnostic preserves any failure or rejection message recorded for the action.
	Diagnostic mo.Option[string]
}

// Target is resolved in the verified registration at invocation. Only targets
// actually returned by a wait have an outcome, even if others later finish.
type Target struct {
	// LocalID is the caller-local session identifier resolved at invocation.
	LocalID string
	// SessionID holds the global session identifier when resolved.
	SessionID mo.Option[string]
	// Attempt holds the targeted attempt number when bound.
	Attempt mo.Option[int64]
	// Outcome holds the terminal outcome returned by the wait for this target.
	Outcome mo.Option[execution.Outcome]
	// Inactive reports that the wait observed no running task or unread outcome.
	Inactive bool
	// StoppedBy identifies the requester that stopped the target; Diagnostic preserves failure detail.
	StoppedBy, Diagnostic mo.Option[string]
}

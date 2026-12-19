package delegation

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Verified delegation operations, independent of names reported by a driver.
const (
	Start                          = "subagent_start"
	Send                           = "subagent_send"
	Wait                           = "subagent_wait"
	ToolEffect execution.EventKind = "tool_effect"
)

// Action links an invocation to its own committed effect and observation.
// The three positions are independent: an observer can leave before an effect commits.
type Action struct {
	ID, Owner, Tool             string
	CallerSessionID             mo.Option[string]
	CallerAttempt, CallerPrompt mo.Option[int64]
	Invoked                     int64
	InvokedAt                   time.Time
	Effect, Returned            mo.Option[int64]
	TargetID                    mo.Option[string]
	TargetAttempt               mo.Option[int64]
	// Only acceptance can bind an attempt to a transcript position. A refused
	// candidate's prompt number can be reused by an unrelated later attempt.
	TargetPrompt, TargetSeq, TargetCursor mo.Option[int64]
	Targets                               []Target
	Any                                   bool
	Timeout                               time.Duration
	TimedOut                              mo.Option[bool]
	Diagnostic                            mo.Option[string]
}

// Target is resolved in the verified registration at invocation. Only targets
// actually returned by a wait have an outcome, even if others later finish.
type Target struct {
	LocalID               string
	SessionID             mo.Option[string]
	Attempt               mo.Option[int64]
	Outcome               mo.Option[execution.Outcome]
	StoppedBy, Diagnostic mo.Option[string]
}

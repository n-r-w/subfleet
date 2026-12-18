package execution

import (
	"errors"

	"github.com/samber/mo"
)

// Attempt tracks how far the current input has progressed toward acceptance.
type Attempt uint8

// Attempt phases distinguish possible delivery from committed acceptance.
const (
	Preparing    Attempt = iota // Preparing has not crossed the input barrier.
	Dispatching                 // Dispatching may have reached the backend.
	Acknowledged                // Acknowledged has a committed acceptance.
)

// Failure codes for input delivery and terminal observations.
const (
	CodeLaunch     = "launch_failed"
	CodeSubmission = "submission_uncertain"
	CodeQueued     = "prompt_queued"
	CodeRefused    = "prompt_refused"
	CodeTurn       = "turn_failed"
	CodeCorrupted  = "session_corrupted"
)

// Failure records uncertainty only for input that crossed its barrier but lacks acknowledgment.
func (a Attempt) Failure(code string, cause error) FailureError {
	return FailureError{
		Code:           code,
		Cause:          cause,
		Uncertain:      a == Dispatching,
		MayHaveEffects: false,
	}
}

// SubmissionFailure gives explicit backend evidence precedence over the dispatch barrier.
func (a Attempt) SubmissionFailure(code string, cause error) FailureError {
	if code == CodeLaunch && a == Dispatching {
		return a.Failure(CodeSubmission, cause)
	}
	failure := Preparing.Failure(code, cause)
	failure.MayHaveEffects = code == CodePromptHandled || code == CodeQueued
	return failure
}

// Settlement is the outcome produced by the backend's terminal observation.
type Settlement struct {
	Response     string
	Failure      error
	Stopped      bool
	NonResumable bool
}

// NextPrompt leaves the reserved first number in place until acknowledgment.
func (s State) NextPrompt(number int64) int64 {
	if s.Status == Starting {
		return number
	}
	return number + 1
}

// BeginTurn replaces the previous result only on acceptance.
func (s State) BeginTurn() State {
	s.Status = Running
	s.Outcome = mo.None[Outcome]()
	s.Response = mo.None[string]()
	s.Failure = mo.None[FailureError]()
	return s
}

// Fail settles unfinished work; losing a handle cannot replace a terminal result.
func (s State) Fail(status Status, failure FailureError) State {
	if s.Outcome.IsSome() {
		return s
	}
	s.Status = status
	s.Outcome = mo.Some(Failed)
	s.Failure = mo.Some(failure)
	return s
}

// Settle applies a terminal observation only to an active turn.
func (s State) Settle(result Settlement) State {
	if s.Status != Running {
		return s
	}
	s.Status = Idle
	switch {
	case result.Stopped:
		s.Outcome = mo.Some(Stopped)
	case result.Failure == nil:
		s.Outcome = mo.Some(Completed)
		s.Response = mo.Some(result.Response)
	case result.NonResumable:
		return s.Fail(Error, Acknowledged.Failure(CodeCorrupted, result.Failure))
	default:
		return s.Fail(Idle, Acknowledged.Failure(CodeTurn, result.Failure))
	}
	return s
}

// Stop settles only unfinished work after draining the retiring handle.
func (s State) Stop(status Status, attempt Attempt) State {
	if s.Outcome.IsSome() {
		return s
	}
	if s.Status == Starting && attempt == Dispatching {
		s.Failure = mo.Some(attempt.Failure(CodeSubmission, errors.New("stopped before backend acceptance")))
	}
	s.Status, s.Outcome = status, mo.Some(Stopped)
	return s
}

// CanResume requires a previously accepted prompt and a bound conversation.
func (s State) CanResume(accepted bool, backendID string) bool {
	return s.Status == Suspended && accepted && backendID != ""
}

// AfterRelease allows continuation only after a successful release of a bound conversation.
func (s State) AfterRelease(backendID string, closeErr error) Status {
	if s.Status == Starting || backendID == "" || closeErr != nil {
		return Error
	}
	return Suspended
}

// WithWriteFault exposes a failed write without replacing a committed outcome.
func (s State) WithWriteFault(failure FailureError) State {
	s.Status = Error
	if s.Outcome.IsNone() {
		s.Outcome = mo.Some(Failed)
	}
	s.Failure = mo.Some(failure)
	return s
}

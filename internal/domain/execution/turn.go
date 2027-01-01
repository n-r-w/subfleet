package execution

import (
	"errors"

	"github.com/samber/mo"
)

// Attempt tracks how far the current input has progressed toward acceptance.
type Attempt string

// An admitted candidate remains pending until acceptance or a separate disposition.
const (
	Preparing    Attempt = "preparing"
	Dispatching  Attempt = "dispatching"
	Queued       Attempt = "queued"
	Acknowledged Attempt = "acknowledged"
	Refused      Attempt = "refused"
	Canceled     Attempt = "canceled"
	Uncertain    Attempt = "uncertain"
	unsuccessful Attempt = "unsuccessful"
)

// Pending reports whether the candidate still needs a disposition before another admission.
func (a Attempt) Pending() bool {
	return a == Preparing || a == Dispatching || a == Queued
}

// HasActiveWork reports whether a delegated session is starting, running, or admitting input.
func (a Attempt) HasActiveWork(status Status) bool {
	return status == Starting || status == Running || a.Pending()
}

// HasRetainedWork identifies cleanup obligations independent of active input.
func HasRetainedWork(status Status, hasRuntime, hasRetainedStop bool) bool {
	return (hasRuntime && status == Error) || hasRetainedStop
}

// Admit advances candidate identity without transferring ownership of the accepted result.
func (s State) Admit() State {
	s.CandidateStop = mo.None[string]()
	s.Version.AttemptID++
	s.Version.Revision++
	s.Attempt = Preparing
	return s
}

// Disposition classifies an unsuccessful candidate independently of the current turn.
func (f FailureError) Disposition() Attempt {
	switch {
	case f.Code == CodeShutdown:
		return Canceled
	case f.Uncertain:
		return Uncertain
	case f.Code == CodeRefused:
		return Refused
	default:
		return unsuccessful
	}
}

// Failure codes for input delivery and terminal observations.
const (
	CodeLaunch     = "launch_failed"
	CodeShutdown   = "daemon_shutdown"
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
	// Response is the assistant's final text when the turn completed without error.
	Response string
	// Failure holds the terminal error reported by the backend, if any.
	Failure error
	// Stopped reports that the turn ended due to an explicit interruption.
	Stopped bool
	// NonResumable reports that the session cannot safely continue on its existing backend state.
	NonResumable bool
}

// Outcome classifies a terminal observation independently of handle reuse.
func (s Settlement) Outcome() Outcome {
	if s.Stopped {
		return Stopped
	}
	if s.Failure == nil {
		return Completed
	}
	return Failed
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
	s.Attempt = Acknowledged
	s.StoppedBy = mo.None[string]()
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
	if s.Status == Starting {
		s.Attempt = failure.Disposition()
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
	outcome := result.Outcome()
	if outcome == Failed {
		if result.NonResumable {
			return s.Fail(Error, Acknowledged.Failure(CodeCorrupted, result.Failure))
		}
		return s.Fail(Idle, Acknowledged.Failure(CodeTurn, result.Failure))
	}
	s.Outcome = mo.Some(outcome)
	if outcome == Completed {
		s.Response = mo.Some(result.Response)
	}
	return s
}

// Stop settles only unfinished work after draining the retiring handle.
func (s State) Stop(status Status) State {
	if s.Outcome.IsSome() {
		return s
	}
	if s.Status == Starting {
		if s.Attempt == Dispatching {
			s.Failure = mo.Some(s.Attempt.Failure(CodeSubmission, errors.New("stopped before backend acceptance")))
		}
		s.Attempt = Canceled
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

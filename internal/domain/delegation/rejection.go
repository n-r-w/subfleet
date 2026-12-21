package delegation

import "fmt"

// RejectionReason carries a delegation decision without operator text or agent advice.
type RejectionReason uint8

// Rejection reasons returned by session and delegation use cases.
const (
	InvalidOrchestratorToken RejectionReason = iota + 1
	InvalidSession
	PendingSession
	UnknownSession
	UnavailableRole
	DelegationDepthExceeded
	InvalidWorkingDirectory
	BlankDescription
	BlankPrompt
	BlankSessionID
	BlankMessage
	SessionNotResumable
	PreviousMessagePending
	SendDeliveryUnknown
	StartOutcomeUnknown
	StopOutcomeUnknown
	UnreadResult
)

// UnknownOwnedSession does not distinguish an absent ID from an ID owned by someone else.
func UnknownOwnedSession(id string) error {
	return UnknownSession.WithCause(fmt.Errorf("unknown owned session %q", id))
}

// WithCause identifies the reason without altering the diagnostic or its chain.
func (reason RejectionReason) WithCause(cause error) error {
	return RejectionError{
		reason:     reason,
		diagnostic: "",
		cause:      cause,
	}
}

// WithDiagnostic identifies the reason when the use case has no underlying error.
func (reason RejectionReason) WithDiagnostic(diagnostic string) error {
	return RejectionError{
		reason:     reason,
		diagnostic: diagnostic,
		cause:      nil,
	}
}

// RejectionError carries an operator diagnostic and a separate rejection reason.
type RejectionError struct {
	// reason classifies the rejection decision for callers.
	reason RejectionReason
	// diagnostic holds the operator message when no underlying cause error exists.
	diagnostic string
	// cause holds the wrapped underlying error when present.
	cause error
}

// Reason returns the structured rejection decision.
func (e RejectionError) Reason() RejectionReason { return e.reason }

// Error returns the complete original diagnostic.
func (e RejectionError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.diagnostic
}

// Unwrap preserves the cause for internal callers.
func (e RejectionError) Unwrap() error { return e.cause }

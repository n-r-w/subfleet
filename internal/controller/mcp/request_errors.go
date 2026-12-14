package mcp

// RejectionReason carries a delegation decision without operator text or agent advice.
type RejectionReason uint8

// Rejection reasons returned by the delegation use case.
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
)

// WithCause identifies the reason without altering the diagnostic or its chain.
func (reason RejectionReason) WithCause(cause error) error {
	return delegationRejectionError{
		reason:     reason,
		diagnostic: "",
		cause:      cause,
	}
}

// WithDiagnostic identifies the reason when the use case has no underlying error.
func (reason RejectionReason) WithDiagnostic(diagnostic string) error {
	return delegationRejectionError{
		reason:     reason,
		diagnostic: diagnostic,
		cause:      nil,
	}
}

// delegationRejectionError carries an operator diagnostic and a separate rejection reason.
type delegationRejectionError struct {
	reason     RejectionReason
	diagnostic string
	cause      error
}

// Error returns the complete original diagnostic.
func (e delegationRejectionError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.diagnostic
}

// Unwrap preserves the cause for internal callers.
func (e delegationRejectionError) Unwrap() error { return e.cause }

// invalidToolArgumentError is advice produced by MCP input validation itself.
type invalidToolArgumentError string

// Error returns the correction for this MCP input.
func (e invalidToolArgumentError) Error() string { return string(e) }

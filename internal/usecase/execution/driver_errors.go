package execution

// RefusalError marks an explicit backend rejection as distinct from ambiguous delivery.
type RefusalError struct {
	Cause error // Underlying backend rejection error.
}

// Error returns the preserved backend refusal text.
func (r RefusalError) Error() string { return r.Cause.Error() }

// Unwrap exposes the original refusal cause.
func (r RefusalError) Unwrap() error { return r.Cause }

// HandledInputError reports input that ran outside a managed turn and may have had effects.
type HandledInputError struct {
	Cause error // Underlying handled-input diagnostic.
}

// Error returns the preserved handled-input diagnostic.
func (r HandledInputError) Error() string { return r.Cause.Error() }

// Unwrap exposes the original handled-input cause.
func (r HandledInputError) Unwrap() error { return r.Cause }

// QueuedInputError reports input placed on an existing run rather than accepted as a managed turn.
type QueuedInputError struct {
	Cause error // Underlying queue diagnostic.
}

// Error returns the preserved queue diagnostic.
func (r QueuedInputError) Error() string { return r.Cause.Error() }

// Unwrap exposes the original queue diagnostic.
func (r QueuedInputError) Unwrap() error { return r.Cause }

// InputNotSentError proves no prompt reached the backend without retaining the affected handle.
type InputNotSentError struct {
	Cause error // Underlying pre-input failure cause.
}

// Error returns the original pre-input failure text.
func (e InputNotSentError) Error() string { return e.Cause.Error() }

// Unwrap preserves the cause of the pre-input failure.
func (e InputNotSentError) Unwrap() error { return e.Cause }

// SubmissionExitError carries a confirmed submission-time exit and operator-only pane evidence.
type SubmissionExitError struct {
	Cause      error  // Confirmed process exit diagnostic.
	PaneScreen string // Operator-only terminal snapshot captured at exit.
}

// Error returns the original diagnostic without the pane snapshot.
func (e SubmissionExitError) Error() string { return e.Cause.Error() }

// Unwrap preserves the original exit diagnostic.
func (e SubmissionExitError) Unwrap() error { return e.Cause }

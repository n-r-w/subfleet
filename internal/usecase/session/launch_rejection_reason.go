package session

// LaunchRejectionReason describes why the catalog cannot select a launch.
type LaunchRejectionReason uint8

// Launch policy reasons the session use case can distinguish from internal errors.
const (
	LaunchRoleUnavailable LaunchRejectionReason = iota + 1
	LaunchDepthExceeded
)

// WithCause associates a launch decision with its original diagnostic.
func (reason LaunchRejectionReason) WithCause(cause error) error {
	return launchRejectionError{
		reason: reason,
		cause:  cause,
	}
}

// launchRejectionError carries an operator diagnostic and a separate launch decision.
type launchRejectionError struct {
	reason LaunchRejectionReason
	cause  error
}

// Error returns the original catalog error.
func (e launchRejectionError) Error() string {
	if e.cause == nil {
		return ""
	}
	return e.cause.Error()
}

// Unwrap preserves the catalog error chain.
func (e launchRejectionError) Unwrap() error { return e.cause }

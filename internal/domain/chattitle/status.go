package chattitle

import (
	"time"

	"github.com/samber/mo"
)

// FailureKind classifies why a background chat title generation attempt failed.
type FailureKind string

// Supported failure classifications for automatic chat title generation.
const (
	FailureNoBackend   FailureKind = "no_backend"
	FailureTimedOut    FailureKind = "timed_out"
	FailureEmptyOutput FailureKind = "empty_output"
	FailureCommand     FailureKind = "command"
)

// Failure records the most recent failed background chat title generation attempt.
type Failure struct {
	Kind       FailureKind       // Machine-readable failure classification.
	Backend    mo.Option[string] // Selected backend installation name when known.
	Detail     string            // Verbatim external diagnostic or underlying detail when present.
	Timeout    time.Duration     // Configured timeout duration for timed-out attempts.
	OccurredAt time.Time         // Timestamp when the failure occurred.
}

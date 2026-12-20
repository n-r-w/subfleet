package delegation

import (
	"time"

	"github.com/samber/mo"
)

// DefaultWaitTimeout is the observation window when no tighter ceiling applies.
const DefaultWaitTimeout = 1800 * time.Second

// WaitPolicy resolves omitted and explicit wait durations. Its zero value is unbounded.
type WaitPolicy struct {
	// max is the optional positive host ceiling.
	max mo.Option[time.Duration]
}

// NewWaitPolicy applies a positive host ceiling, if supplied.
func NewWaitPolicy(maxWait mo.Option[time.Duration]) WaitPolicy {
	if maxWait.OrEmpty() <= 0 {
		return WaitPolicy{}
	}
	return WaitPolicy{max: maxWait}
}

// Default returns the observation window used for an omitted timeout.
func (p WaitPolicy) Default() time.Duration {
	return min(DefaultWaitTimeout, p.max.OrElse(DefaultWaitTimeout))
}

// Max returns the host ceiling, if any.
func (p WaitPolicy) Max() mo.Option[time.Duration] {
	return p.max
}

// Resolve selects the default for an omitted timeout and rejects explicit values outside the allowed range.
func (p WaitPolicy) Resolve(requested mo.Option[time.Duration]) (time.Duration, error) {
	d, explicit := requested.Get()
	if !explicit {
		return p.Default(), nil
	}
	if ceiling, bounded := p.max.Get(); d <= 0 || (bounded && d > ceiling) {
		return 0, WaitTimeoutError{Policy: p}
	}
	return d, nil
}

// WaitTimeoutError indicates an explicit duration outside the allowed range.
type WaitTimeoutError struct {
	// Policy provides the allowed range for error presentation.
	Policy WaitPolicy
}

// Error describes the validation failure independently of transport syntax.
func (WaitTimeoutError) Error() string {
	return "wait timeout outside the allowed range"
}

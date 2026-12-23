package delegation

import (
	"time"

	"github.com/samber/mo"
)

// defaultWaitTimeout is the observation window when no tighter ceiling applies.
const defaultWaitTimeout = 1800 * time.Second

// WaitPolicy resolves omitted and explicit wait durations. Its zero value is unbounded.
type WaitPolicy struct {
	// max is the optional positive ceiling.
	max mo.Option[time.Duration]
}

// NewWaitPolicy applies a positive ceiling, if supplied.
func NewWaitPolicy(maxWait mo.Option[time.Duration]) WaitPolicy {
	if maxWait.OrEmpty() <= 0 {
		return WaitPolicy{}
	}
	return WaitPolicy{max: maxWait}
}

// Tighten applies an additional positive ceiling without raising the current bound.
func (p WaitPolicy) Tighten(limit mo.Option[time.Duration]) WaitPolicy {
	candidate, ok := limit.Get()
	if !ok || candidate <= 0 {
		return p
	}
	return WaitPolicy{max: mo.Some(min(p.max.OrElse(candidate), candidate))}
}

// Default returns the observation window used for an omitted timeout.
func (p WaitPolicy) Default() time.Duration {
	return min(defaultWaitTimeout, p.max.OrElse(defaultWaitTimeout))
}

// Max returns the ceiling, if any.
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

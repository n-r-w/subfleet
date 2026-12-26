//go:build integration

package operator

import (
	"context"
	"errors"

	"github.com/n-r-w/itestkit/v2"
)

// deadlineExceeded is the fixture status for an expired observation window.
const deadlineExceeded = "DEADLINE_EXCEEDED"

// DeadlineStatus adds deadline classification for bounded negative SSE assertions.
type DeadlineStatus struct{}

// Success returns the default success code for runtime fixtures.
func (DeadlineStatus) Success() string { return itestkit.AlwaysOKStatus().Success() }

// Parse accepts deadlines in addition to the default success code.
func (DeadlineStatus) Parse(raw string) (string, error) {
	if raw == deadlineExceeded {
		return raw, nil
	}
	return itestkit.AlwaysOKStatus().Parse(raw)
}

// FromError classifies deadline errors without treating EOF or a disconnected stream as silence.
func (DeadlineStatus) FromError(err error) (code, message string, ok bool) {
	if errors.Is(err, context.DeadlineExceeded) {
		return deadlineExceeded, err.Error(), true
	}
	return itestkit.AlwaysOKStatus().FromError(err)
}

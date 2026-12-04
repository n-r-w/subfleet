//go:build integration

package harness

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStartupExitKeepsEmittedReadiness verifies that selecting exit cannot erase an earlier signal.
func TestStartupExitKeepsEmittedReadiness(t *testing.T) {
	t.Parallel()
	// Arrange both observations in their production order before the caller selects either one.
	ready := make(chan string, 1)
	done := make(chan error, 1)
	cause := errors.New("fixture recovery disposition refused")
	ready <- "127.0.0.1:19876"
	done <- cause

	// Act on the exit branch with a readiness report still queued.
	err := startupExit(ready, <-done)

	// Assert the expected exit cause cannot be accepted as a pre-readiness failure.
	require.NotErrorIs(t, err, errExitedBeforeReadiness)
	require.ErrorIs(t, err, cause)
	require.ErrorContains(t, err, "after reporting readiness")
}

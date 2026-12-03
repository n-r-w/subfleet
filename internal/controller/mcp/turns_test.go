//go:build !integration

package mcp

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestWaitPreservesCompletedTurnAfterExitDiagnosticFault separates a settled result from the session fault.
func TestWaitPreservesCompletedTurnAfterExitDiagnosticFault(t *testing.T) {
	t.Parallel()
	// Arrange an empty committed response and a later live storage diagnostic.
	view := session.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      session.Error,
		LastSeq:     7,
		Outcome:     mo.Some(session.Completed),
		Response:    mo.Some(""),
		Failure: mo.Some(
			session.FailureError{
				Code:      "storage_write_failed",
				Message:   "original diagnostic write failure",
				Uncertain: false, MayHaveEffects: false,
			},
		),
	}
	// Act by formatting the wait result for that session.
	output := formatWaitTurn(&view)
	// Assert the committed result includes its empty answer but not the unrelated failure.
	require.Equal(t, session.Completed, output.Outcome)
	require.NotNil(t, output.Response)
	require.Empty(t, *output.Response)
	require.Empty(t, output.Error)
	require.Empty(t, output.Code)
}

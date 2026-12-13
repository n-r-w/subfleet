//go:build !integration

package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/session"
)

// TestWaitDefaultsToAllForThirtyMinutes checks the observation options when neither is supplied.
func TestWaitDefaultsToAllForThirtyMinutes(t *testing.T) {
	t.Parallel()
	// Arrange a wait for two sessions without timing or mode options.
	owner := discoveryInput{
		initInput: initInput{},
		Token:     "credential",
	}
	in := waitInput{
		discoveryInput: owner,
		IDs:            []string{"sf-1", "sf-2"},
		Mode:           nil,
		Seconds:        nil,
	}

	// Act by building the wait request.
	ctx := context.WithValue(t.Context(), connectionKey{}, session.Registration{
		Name:      "host",
		Delegated: false,
	})
	request, err := in.validate(ctx)

	// Assert the wait uses the documented defaults and keeps both session IDs.
	require.NoError(t, err)
	require.Equal(t, WaitRequest{
		Credentials: in.credentials(ctx),
		LocalIDs:    in.IDs,
		Any:         false,
		Timeout:     30 * time.Minute,
	}, request)
}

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
		HasRuntime:  false,
		Outcome:     mo.Some(session.Completed),
		Response:    mo.Some(""),
		Failure: mo.Some(
			session.FailureError{
				Code:           "storage_write_failed",
				Message:        "original diagnostic write failure",
				Uncertain:      false,
				MayHaveEffects: false,
			},
		),
	}
	// Act by formatting the wait result for that session.
	output := formatWaitTurn(&view)
	// Assert the committed result includes its empty answer but not the unrelated failure.
	empty := ""
	require.Equal(t, turnOutput{
		ID:       "sf-1",
		Outcome:  session.Completed,
		Response: &empty,
	}, output)
}

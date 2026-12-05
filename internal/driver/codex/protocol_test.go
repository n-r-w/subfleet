//go:build !integration

package codex

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestStartReplyCannotReuseTurnIdentity verifies that a fresh native turn cannot alias a retired one.
func TestStartReplyCannotReuseTurnIdentity(t *testing.T) {
	t.Parallel()
	// Arrange a protocol that has previously observed one native turn.
	const previous = "previous"
	s := protocol{
		handle:    nil,
		plan:      launchSnapshot{},
		nextID:    0,
		thread:    "",
		active:    observedTurn{},
		seen:      map[string]struct{}{previous: {}},
		uncertain: nil,
		loss:      nil,
		draining:  false,
		drained:   nil,
	}

	// Act on a reused identity, a blank identity and a valid new identity.
	_, duplicate := s.acceptedID(turnStart, "", jsontext.Value(`{"turn":{"id":"previous"}}`))
	_, blank := s.acceptedID(turnStart, "", jsontext.Value(`{"turn":{"id":" "}}`))
	id, accepted := s.acceptedID(turnStart, "", jsontext.Value(`{"turn":{"id":"new"}}`))

	// Assert only the new native identity may own the next turn.
	require.ErrorContains(t, duplicate, previous)
	require.Error(t, blank)
	require.NoError(t, accepted)
	require.Equal(t, "new", id)
}

// TestRPCRefusalKeepsData verifies that a malformed error cannot be treated as a definite refusal.
func TestRPCRefusalKeepsData(t *testing.T) {
	t.Parallel()
	// Arrange a complete refusal and a contradictory response with both variants.
	original := jsontext.Value(`{"code":-32000,"message":"wrong state!\nsecond line.","data":{"reason":"detail!"}}`)
	refusal := envelope{
		Version: rpcVersion,
		ID:      nil,
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   original,
	}
	both := envelope{
		Version: rpcVersion,
		ID:      nil,
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{}`),
		Error:   original,
	}

	// Act on the correlated replies.
	_, refusalErr := refusal.response(turnSteer)
	_, invalidErr := both.response(turnSteer)

	// Assert that only the valid refusal carries a native error classification and retains its full text.
	var native rpcError
	require.ErrorAs(t, refusalErr, &native)
	require.ErrorContains(t, refusalErr, "-32000: wrong state!\nsecond line.\n{\"reason\":\"detail!\"}")
	require.Error(t, invalidErr)
	require.NotErrorAs(t, invalidErr, &native)
}

// TestNativeToolProgressKeepsStatus verifies that a nonzero command exit is tool progress, not a result.
func TestNativeToolProgressKeepsStatus(t *testing.T) {
	t.Parallel()
	// Arrange a native item whose command failed after writing output.
	n := notification{
		ThreadID:  "thread",
		TurnID:    "turn",
		Turn:      nativeTurn{},
		Error:     turnError{},
		WillRetry: false,
		Item: jsontext.Value(
			`{"type":"commandExecution","id":"cmd","command":"fixture","exitCode":2,"aggregatedOutput":"native detail"}`,
		),
	}

	// Act on the started and completed item notifications.
	var turn observedTurn
	started, _ := turn.progress(n, itemStarted)
	finished, _ := turn.progress(n, itemCompleted)

	// Assert correlation and useful failure details at the progress boundary.
	require.Equal(t, state.ToolCall, started.Kind)
	require.Equal(t, "cmd", started.ToolID)
	require.Equal(t, "fixture", started.Text)
	require.Equal(t, state.ToolResult, finished.Kind)
	require.Equal(t, started.ToolID, finished.ToolID)
	require.True(t, finished.Failed)
	require.Contains(t, finished.Text, "code 2\nnative detail")
}

// TestExtraArgsCannotOverrideRole verifies split, attached and quoted configuration keys.
func TestExtraArgsCannotOverrideRole(t *testing.T) {
	t.Parallel()
	// Arrange a benign override and selectors that would bypass transport or role settings.
	allowed := []string{"--config", "fixture=true"}
	blocked := [][]string{
		{"--listen=stdio://"},
		{"-sread-only"},
		{`-c="permissions".default=unrestricted`},
		{"--config"},
	}

	// Act and assert that only the benign override is valid.
	require.NoError(t, validateExtraArgs(allowed))
	for _, args := range blocked {
		require.Error(t, validateExtraArgs(args), args)
	}
}

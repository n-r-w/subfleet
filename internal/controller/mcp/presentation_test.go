//go:build !integration

package mcp

import (
	"errors"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestPresentToolErrorKeepsServerCause checks that the public result does not replace the operator's error chain.
func TestPresentToolErrorKeepsServerCause(t *testing.T) {
	t.Parallel()
	// Arrange a failure with a nested storage cause and an independently chosen public message.
	cause := errors.New("original write error\nsecond line")
	original := fmt.Errorf("reserve session: %w", cause)

	// Act by building the tool error.
	result := presentToolError("Could not start the subagent.", original)

	// Assert the SDK retains the original error for server-side inspection.
	require.Same(t, original, result.GetError())
	require.ErrorIs(t, result.GetError(), cause)
}

// TestDelegationRejectionWithoutCause separates the operator diagnostic from the public advice.
func TestDelegationRejectionWithoutCause(t *testing.T) {
	t.Parallel()
	// Arrange a cause-less application rejection whose diagnostic is not agent advice.
	const diagnostic = "application rejected an empty follow-up"
	rejection := BlankMessage.WithDiagnostic(diagnostic)

	// Act by presenting that rejection.
	result := presentToolError(toolErrorMessage(toolSend, rejection), rejection)

	// Assert the operator still sees the cause-less diagnostic, while the caller receives a correction.
	require.EqualError(t, result.GetError(), diagnostic)
	require.NoError(t, errors.Unwrap(result.GetError()))
	require.Equal(t, errorOutput{Error: "message must not be blank"}, result.StructuredContent)
}

// TestPresentSendErrorWithKnownEffects distinguishes known effects from refusal or uncertain delivery.
func TestPresentSendErrorWithKnownEffects(t *testing.T) {
	t.Parallel()
	// Arrange a follow-up handled without starting a managed task.
	failure := session.FailureError{
		Code:           session.CodePromptHandled,
		Message:        "original extension diagnostic",
		Uncertain:      false,
		MayHaveEffects: true,
	}

	// Act by presenting the failed send.
	result := presentToolError(toolErrorMessage(toolSend, failure), failure)

	// Assert the dedicated guidance is the complete payload in both representations.
	const advice = "The message did not start a new task. Check the session with status before repeating it."
	require.True(t, result.IsError)
	require.Equal(t, errorOutput{Error: advice}, result.StructuredContent)
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.JSONEq(t, `{"error":"`+advice+`"}`, content.Text)
	require.Equal(t, failure, result.GetError())
}

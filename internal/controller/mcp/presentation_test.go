//go:build !integration

package mcp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/session"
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
	payload, ok := result.StructuredContent.(errorOutput)
	require.True(t, ok)
	require.NotEmpty(t, payload.Error)
	require.NotContains(t, payload.Error, diagnostic)
}

// TestPresentSendErrorWithKnownEffects keeps driver diagnostics out of both public representations.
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

	// Assert the public payloads agree and only the server retains the driver failure.
	require.True(t, result.IsError)
	payload, ok := result.StructuredContent.(errorOutput)
	require.True(t, ok)
	require.NotEmpty(t, payload.Error)
	require.NotContains(t, payload.Error, failure.Message)
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.JSONEq(t, string(body), content.Text)
	require.Equal(t, failure, result.GetError())
}

// TestReportToolFailureLogsContextWithoutToken verifies MCP error logs include safe call metadata and omit secrets.
//
//nolint:paralleltest // Replaces the process-wide slog default logger for the duration of the test.
func TestReportToolFailureLogsContextWithoutToken(t *testing.T) {
	// Arrange a JSON slog default logger and a bound connection with a secret token in the tool input.
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const secretToken = "super-secret-bearer-token"
	ctx := context.WithValue(t.Context(), connectionKey{}, session.Registration{
		Name:      "pi",
		Delegated: true,
	})
	proof := initInput{SessionToken: secretToken}
	owner := discoveryInput{
		initInput: proof,
		Token:     secretToken,
	}
	attrs := callLogAttrs(ctx, startInput{
		discoveryInput: owner,
		Agent:          "reviewer",
		CWD:            "/work/repo",
		Description:    "check diff",
		Prompt:         "inspect changes",
	})

	// Act by logging the tool failure with the extracted safe attributes.
	reportToolFailure(ctx, toolStart, errors.New("backend unavailable"), attrs...)

	// Assert the warning includes registration, agent, cwd, description and error while excluding the token.
	require.NotContains(t, buf.String(), secretToken)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "WARN", entry["level"])
	require.Equal(t, toolStart, entry["tool"])
	require.Equal(t, "pi", entry["registration"])
	require.Equal(t, "reviewer", entry["agent"])
	require.Equal(t, "/work/repo", entry["cwd"])
	require.Equal(t, "check diff", entry["description"])
	require.Equal(t, "backend unavailable", entry["error"])
}

//go:build !integration

package mcp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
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

// TestWorkflowRefusal keeps the domain diagnostic on the server and the authored goal in the reply.
func TestWorkflowRefusal(t *testing.T) {
	t.Parallel()
	// Arrange a private diagnostic and an authored goal containing a bearer-shaped example.
	const diagnostic = "private move detail"
	goal := "sfs_" + strings.Repeat("a", 64)
	var stage workflow.Stage
	stage.Goal = goal
	var run workflow.Run
	run.Status = workflow.Active
	run.Route = []string{"first"}
	run.Definition.Stages = map[string]workflow.Stage{"first": stage}
	refusal := WorkflowError{
		Reason:  fmt.Errorf("%s: %w", diagnostic, workflow.ErrBlankBasis),
		Cause:   nil,
		Current: mo.Some(run),
	}

	// Act through the same error path as a refused move.
	result := reportToolFailure(t.Context(), toolTransition, refusal)

	// Assert the server retains the chain and both public fields carry only the authorized details.
	require.True(t, result.IsError)
	require.ErrorIs(t, result.GetError(), workflow.ErrBlankBasis)
	require.Contains(t, result.GetError().Error(), diagnostic)
	var payload errorOutput
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &payload))
	require.Equal(t, result.StructuredContent, payload)
	require.NotContains(t, payload.Error, diagnostic)
	require.Contains(t, payload.Error, goal)
}

// TestMisplacedBearerAdvice keeps credentials out of validation errors on both sides of the tool call.
func TestMisplacedBearerAdvice(t *testing.T) {
	t.Parallel()
	// Arrange a validation diagnostic with a misplaced bearer and non-secret context.
	token := "sfo_" + strings.Repeat("b", 64)
	cause := invalidToolArgumentError("invalid input " + token + " for sf-1")

	// Act through the common validation error path.
	result := presentToolError(string(cause), cause)

	// Assert only the credential is withheld in both representations and the server diagnostic.
	require.True(t, result.IsError)
	for _, message := range []string{
		result.StructuredContent.(errorOutput).Error, result.Content[0].(*mcp.TextContent).Text, result.GetError().Error(),
	} {
		require.NotContains(t, message, token)
		require.Contains(t, message, "sf-1")
	}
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

	// Arrange misplaced credentials in a batch, wait mode and diagnostic.
	proofValue := "sfs_" + strings.Repeat("a", 64)
	ownerValue := "sfo_" + strings.Repeat("b", 64)
	ids := []string{"sf-1", proofValue, ownerValue}
	buf.Reset()

	// Act without relying on a particular daemon log handler.
	attrs = callLogAttrs(ctx, waitInput{
		discoveryInput: owner,
		IDs:            ids,
		Mode:           &ownerValue,
		Seconds:        nil,
	})
	reportToolFailure(ctx, toolWait, errors.New("bad ID "+proofValue), attrs...)

	// Assert the logged batch preserves ordinary IDs and leaves the original arguments untouched.
	require.NotContains(t, buf.String(), proofValue)
	require.NotContains(t, buf.String(), ownerValue)
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	batch := entry["local_session_ids"].([]any)
	require.Len(t, batch, len(ids))
	require.Equal(t, "sf-1", batch[0])
	require.Equal(t, []string{"sf-1", proofValue, ownerValue}, ids)
}

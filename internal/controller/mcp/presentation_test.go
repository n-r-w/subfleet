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

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestPresentToolErrorKeepsServerCause checks that the public result does not replace the operator's error chain.
func TestPresentToolErrorKeepsServerCause(t *testing.T) {
	t.Parallel()
	// Arrange a failure with a nested storage cause and an independently chosen public message.
	cause := errors.New("original write error\nsecond line sfo_" + strings.Repeat("a", 64))
	original := fmt.Errorf("reserve session: %w", cause)

	// Act by building the tool error.
	result := reportToolFailure(t.Context(), nil, toolStart, original)

	// Assert the SDK retains the original error for server-side inspection.
	require.Same(t, original, result.GetError())
	require.ErrorIs(t, result.GetError(), cause)
}

// TestWorkflowRefusal keeps the domain diagnostic on the server and the authored goal in the reply.
func TestWorkflowRefusal(t *testing.T) {
	t.Parallel()
	// Arrange a private diagnostic and an authored goal containing a bearer-shaped example.
	const diagnostic = "private move detail"
	goal := "sfo_" + strings.Repeat("a", 64)
	var stage workflow.Stage
	stage.Goal = goal
	var run workflow.Run
	run.Status = workflow.Active
	run.Route = []string{"first"}
	run.Definition.Stages = map[string]workflow.Stage{"first": stage}
	refusal := workflow.OperationError{
		Reason:  fmt.Errorf("%s: %w", diagnostic, workflow.ErrBlankBasis),
		Cause:   nil,
		Current: mo.Some(run),
	}

	// Act through the same error path as a refused move.
	result := reportToolFailure(t.Context(), nil, toolTransition, refusal)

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

// TestMisplacedBearerAdvice keeps a rejected ID intact on the server and out of both public representations.
func TestMisplacedBearerAdvice(t *testing.T) {
	t.Parallel()
	// Arrange a misplaced owner token inside a longer invalid session ID.
	token := "sfo_" + strings.Repeat("b", 64)
	id := "private-session-" + token
	original := errors.New("unknown session " + id)
	cause := delegation.UnknownSession.WithCause(original)

	// Act through the same rejection path as an authenticated status lookup.
	result := reportToolFailure(t.Context(), nil, toolStatus, cause)

	// Assert the operator retains the complete diagnosis, while the caller receives no part of the bad ID.
	require.True(t, result.IsError)
	require.ErrorIs(t, result.GetError(), original)
	require.EqualError(t, result.GetError(), original.Error())
	for _, message := range []string{
		result.StructuredContent.(errorOutput).Error, result.Content[0].(*mcp.TextContent).Text,
	} {
		require.NotEmpty(t, message)
		require.NotContains(t, message, "private-session-")
		require.NotContains(t, message, token)
	}
}

// TestDelegationRejectionWithoutCause separates the operator diagnostic from the public advice.
func TestDelegationRejectionWithoutCause(t *testing.T) {
	t.Parallel()
	// Arrange a cause-less application rejection whose diagnostic is not agent advice.
	const diagnostic = "application rejected an empty follow-up"
	rejection := delegation.BlankMessage.WithDiagnostic(diagnostic)

	// Act by presenting that rejection.
	result := reportToolFailure(t.Context(), nil, toolSend, rejection)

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
	failure := execution.FailureError{
		Code:           execution.CodePromptHandled,
		Cause:          errors.New("original extension diagnostic"),
		Uncertain:      false,
		MayHaveEffects: true,
	}

	// Act by presenting the failed send.
	result := reportToolFailure(t.Context(), nil, toolSend, failure)

	// Assert the public payloads agree and only the server retains the driver failure.
	require.True(t, result.IsError)
	payload, ok := result.StructuredContent.(errorOutput)
	require.True(t, ok)
	require.NotEmpty(t, payload.Error)
	require.NotContains(t, payload.Error, failure.Error())
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.JSONEq(t, string(body), content.Text)
	require.Equal(t, failure, result.GetError())
}

// TestAutomaticErrorDisposition verifies that only eligible failures carry a structured disposition.
func TestAutomaticErrorDisposition(t *testing.T) {
	t.Parallel()
	// Arrange automatic and ordinary callers and representative rejection reasons.
	for _, automatic := range []bool{false, true} {
		ctx := context.WithValue(t.Context(), managedKey{}, ManagedPrincipal{
			Binding: delegation.ManagedBinding{
				Owner:             "orch-1",
				Epoch:             1,
				AutomaticDelivery: automatic,
			},
			HasSessions: false,
			HasRuns:     false,
			ToolsListed: nil,
			WaitPolicy:  delegation.WaitPolicy{},
		})
		for reason, disposition := range map[delegation.RejectionReason]string{
			delegation.UnreadResult: "unread", delegation.SendDeliveryUnknown: "uncertain",
			delegation.PreviousMessagePending: "", delegation.BlankMessage: "",
		} {
			// Act by presenting the typed rejection for a send.
			result := reportToolFailure(ctx, nil, toolSend, reason.WithDiagnostic("internal detail"))
			// Assert the disposition is only in structured content for automatic callers.
			body, err := json.Marshal(result.StructuredContent)
			require.NoError(t, err)
			var fields map[string]string
			require.NoError(t, json.Unmarshal(body, &fields))
			if automatic && disposition != "" {
				require.Equal(t, disposition, fields["disposition"])
			} else {
				require.NotContains(t, fields, "disposition")
			}
			require.Empty(t, result.Meta)
			require.NotContains(t, result.Content[0].(*mcp.TextContent).Text, `"disposition"`)
		}
	}
}

// TestReportToolFailureLogsContext records original diagnostics and selected metadata without dumping inputs.
//
//nolint:paralleltest // Replaces the process-wide slog default logger for the duration of the test.
func TestReportToolFailureLogsContext(t *testing.T) {
	// Arrange a JSON slog default logger and a bound connection with a secret token in the tool input.
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const secretToken = "super-secret-bearer-token"
	ctx := context.WithValue(t.Context(), connectionKey{}, mo.Some("sf-7"))
	owner := discoveryInput{Token: secretToken}
	attrs := callLogAttrs(ctx, startInput{
		discoveryInput: owner,
		Agent:          "reviewer",
		CWD:            "/work/repo",
		Description:    "check diff",
		Prompt:         "inspect changes",
	})

	// Act by logging the tool failure with the selected attributes.
	reportToolFailure(ctx, nil, toolStart, errors.New("backend unavailable"), attrs...)

	// Assert the warning includes call metadata and the error without collecting the owner credential.
	require.NotContains(t, buf.String(), secretToken)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "WARN", entry["level"])
	require.Equal(t, toolStart, entry["tool"])
	require.Equal(t, "sf-7", entry["session_id"])
	require.Equal(t, "reviewer", entry["agent"])
	require.Equal(t, "/work/repo", entry["cwd"])
	require.Equal(t, "check diff", entry["description"])
	require.Equal(t, "backend unavailable", entry["error"])

	// Arrange misplaced credentials in a batch and diagnostic.
	otherToken := "sfo_" + strings.Repeat("a", 64)
	ownerValue := "sfo_" + strings.Repeat("b", 64)
	ids := []string{"sf-1", otherToken, ownerValue}
	buf.Reset()

	// Act without relying on a particular daemon log handler.
	attrs = callLogAttrs(ctx, waitInput{
		discoveryInput: owner,
		IDs:            ids,
		Seconds:        nil,
	})
	reportToolFailure(ctx, nil, toolWait, errors.New("bad ID "+otherToken), attrs...)

	// Assert the logged batch preserves ordinary IDs and leaves the original arguments untouched.
	require.NotContains(t, buf.String(), secretToken)
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	batch := entry["local_session_ids"].([]any)
	require.Len(t, batch, len(ids))
	require.Equal(t, []any{"sf-1", otherToken, ownerValue}, batch)
	require.NotContains(t, entry, "mode")
	require.Equal(t, "bad ID "+otherToken, entry["error"])
	require.Equal(t, []string{"sf-1", otherToken, ownerValue}, ids)
}

// TestWorkflowUnavailablePresentationAndLogging checks ErrWorkflowsUnavailable presentation and OperationError logging.
//
//nolint:paralleltest // Replaces the process-wide slog default logger for the duration of the test.
func TestWorkflowUnavailablePresentationAndLogging(t *testing.T) {
	// Arrange a JSON slog default logger.
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	// Act by reporting plain workflow.ErrWorkflowsUnavailable.
	unavailableResult := reportToolFailure(t.Context(), nil, toolWorkflowList, workflow.ErrWorkflowsUnavailable)

	// Assert the public message is explicit, server error is preserved, and a WARN log is emitted.
	require.True(t, unavailableResult.IsError)
	require.ErrorIs(t, unavailableResult.GetError(), workflow.ErrWorkflowsUnavailable)
	payload, ok := unavailableResult.StructuredContent.(errorOutput)
	require.True(t, ok)
	require.Equal(t, "Workflows are unavailable.", payload.Error)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "WARN", entry["level"])
	require.Equal(t, toolWorkflowList, entry["tool"])

	// Arrange a workflow.OperationError and reset the log buffer.
	buf.Reset()
	opErr := workflow.OperationError{
		Reason:  workflow.ErrRunUnavailable,
		Cause:   nil,
		Current: mo.None[workflow.Run](),
	}

	// Act by reporting the workflow operation error.
	opResult := reportToolFailure(t.Context(), nil, toolInspect, opErr)

	// Assert the public reply carries workflow advice without emitting a duplicate WARN log.
	require.True(t, opResult.IsError)
	require.ErrorIs(t, opResult.GetError(), workflow.ErrRunUnavailable)
	require.Empty(t, buf.String())
}

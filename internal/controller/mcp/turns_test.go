//go:build !integration

package mcp

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestWaitPreservesOmission checks that the controller leaves the timeout decision to the caller policy.
func TestWaitPreservesOmission(t *testing.T) {
	t.Parallel()
	// Arrange a wait for two sessions without timing or mode options.
	owner := discoveryInput{
		Token: "credential",
	}
	in := waitInput{
		discoveryInput: owner,
		IDs:            []string{"sf-1", "sf-2"},
		Seconds:        nil,
	}

	// Act by building the wait request.
	request, err := in.validate()

	// Assert mode defaults to all and the timeout stays unspecified.
	require.NoError(t, err)
	require.Equal(t, WaitRequest{
		LocalIDs: in.IDs,
		Timeout:  mo.None[time.Duration](),
	}, request)
}

// TestWaitDurationConversion rounds up positive fractional nanoseconds and rejects invalid seconds.
func TestWaitDurationConversion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		seconds float64
		want    time.Duration
	}{
		{"sub-nanosecond", 1e-12, time.Nanosecond},
		{"just above the ceiling", 150.0000000001, 150*time.Second + time.Nanosecond},
		{"zero", 0, 0},
		{"negative", -1, 0},
		{"not a number", math.NaN(), 0},
		{"infinite", math.Inf(1), 0},
		{"overflow", float64(math.MaxInt64) / float64(time.Second), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an explicit timeout in seconds.
			in := waitInput{
				discoveryInput: discoveryInput{},
				IDs:            []string{"sf-1"},
				Seconds:        &tc.seconds,
			}
			// Act by building the wait request.
			request, err := in.validate()

			// Assert valid requests round up and unrepresentable or nonpositive inputs fail.
			if tc.want == 0 {
				var invalid invalidToolArgumentError
				require.ErrorAs(t, err, &invalid)
				return
			}
			require.NoError(t, err)
			require.Equal(t, mo.Some(tc.want), request.Timeout)
		})
	}
}

// TestWaitPreservesCompletedTurnAfterExitDiagnosticFault separates a settled result from the session fault.
func TestWaitPreservesCompletedTurnAfterExitDiagnosticFault(t *testing.T) {
	t.Parallel()
	// Arrange an empty committed response and a later live storage diagnostic.
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Error,
		Version: execution.Version{
			Revision:  7,
			AttemptID: 1,
		},
		Attempt:    execution.Acknowledged,
		LastSeq:    7,
		HasRuntime: false,
		Outcome:    mo.Some(execution.Completed),
		Response:   mo.Some(""),
		Failure: mo.Some(
			execution.FailureError{
				Code:           "storage_write_failed",
				Cause:          errors.New("original diagnostic write failure"),
				Uncertain:      false,
				MayHaveEffects: false,
			},
		),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
	}
	// Act by formatting the wait result for that session.
	output := formatWaitTurn(&view)
	// Assert the committed result includes its empty answer but not the unrelated failure.
	empty := ""
	require.Equal(t, turnOutput{
		StoppedBy: "",
		ID:        "sf-1",
		Outcome:   execution.Completed,
		Response:  &empty,
	}, output)
}

// TestReadStatusValidatesBlankIDBeforeAuth checks subagent_status rejects blank session_id before auth.
func TestReadStatusValidatesBlankIDBeforeAuth(t *testing.T) {
	t.Parallel()
	// Arrange an in-memory MCP service with nil usecase so any usecase call would panic.
	service := New(nil, "test")
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })
	sessionID := openInMemoryMCPSession(t, service)

	// Act by calling subagent_status with a blank session_id.
	const call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"subagent_status",` +
		`"arguments":{"orchestrator_token":"token","session_id":" \t "}}}`
	response := postInMemoryMCP(t, service, sessionID, call)

	// Assert a tool error is returned without touching VerifyOrchestrator.
	require.Equal(t, http.StatusOK, response.Code, "%s", response.Body)
	var reply struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
	require.True(t, reply.Result.IsError)
}

// TestWaitTurnsValidatesArgumentsBeforeAuth checks subagent_wait validates arguments before auth.
func TestWaitTurnsValidatesArgumentsBeforeAuth(t *testing.T) {
	t.Parallel()
	// Arrange an in-memory MCP service with nil usecase so any usecase call would panic.
	service := New(nil, "test")
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })
	sessionID := openInMemoryMCPSession(t, service)

	cases := []struct {
		name      string
		arguments string
	}{
		{
			name:      "empty session ids",
			arguments: `{"orchestrator_token":"token","session_ids":[]}`,
		},
		{
			name:      "blank session id",
			arguments: `{"orchestrator_token":"token","session_ids":[" "]}`,
		},
		{
			name:      "removed mode",
			arguments: `{"orchestrator_token":"token","session_ids":["sf-1"],"mode":"all"}`,
		},
		{
			name:      "non-positive timeout",
			arguments: `{"orchestrator_token":"token","session_ids":["sf-1"],"timeout_seconds":0}`,
		},
	}
	for i, tc := range cases {
		// Act by calling subagent_wait with invalid arguments.
		const frame = `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"subagent_wait","arguments":%s}}`
		response := postInMemoryMCP(t, service, sessionID, fmt.Sprintf(frame, i+2, tc.arguments))

		// Assert a tool error is returned without touching VerifyOrchestrator.
		require.Equal(t, http.StatusOK, response.Code, "%s: %s", tc.name, response.Body)
		var reply struct {
			Result struct {
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
		require.True(t, reply.Result.IsError, "%s", tc.name)
	}
}

// openInMemoryMCPSession completes an in-memory Streamable HTTP handshake for unit tests.
func openInMemoryMCPSession(t *testing.T, service *Service) string {
	t.Helper()
	const (
		handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
			`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
		initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	)
	response := postInMemoryMCP(t, service, "", handshake)
	require.Equal(t, http.StatusOK, response.Code, "%s", response.Body)
	sessionID := response.Header().Get("Mcp-Session-Id")
	require.NotEmpty(t, sessionID)
	response = postInMemoryMCP(t, service, sessionID, initialized)
	require.Equal(t, http.StatusAccepted, response.Code, "%s", response.Body)
	return sessionID
}

// postInMemoryMCP sends one in-memory Streamable HTTP request directly to ServeHTTP.
func postInMemoryMCP(t *testing.T, service *Service, sessionID, payload string) *httptest.ResponseRecorder {
	t.Helper()
	const (
		protocol      = "2025-11-25"
		acceptHeader  = "Accept"
		contentType   = "Content-Type"
		jsonType      = "application/json"
		acceptedTypes = jsonType + ", text/event-stream"
		sessionHeader = "Mcp-Session-Id"
	)
	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		mcpwire.Path,
		strings.NewReader(payload),
	)
	request.Header.Set("Authorization", "Bearer subfleet-bridge")
	request.Header.Set(acceptHeader, acceptedTypes)
	request.Header.Set(contentType, jsonType)
	if sessionID != "" {
		request.Header.Set(sessionHeader, sessionID)
		request.Header.Set(protocolHeader, protocol)
	}
	response := httptest.NewRecorder()
	service.ServeHTTP(response, request)
	return response
}

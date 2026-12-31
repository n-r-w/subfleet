//go:build !integration

package settlement

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
)

// TestToolResultContent distinguishes plain text from structured data and absent results.
func TestToolResultContent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fields, output, server, tool string
		failed                             bool
	}{
		{"bodyless", "", "", "", "", false},
		{"empty", `,"content":[]`, "", "", "", false},
		{"text", `,"content":[{"type":"text","text":" one "},{"type":"text","text":"two"}]`, " one \ntwo", "", "", false},
		{"annotated", `,"content":[{"type":"text","text":"ok","extra":false}]`, "ok", "", "", false},
		{"opaque details", `,"details":{"exitCode":0}`, "", "", "", false},
		{
			"nested payload", `,"toolName":"mcp__other__workflow_exit","content":[{"type":"text","text":"fallback"}],` +
				`"details":{"structuredContent":{"n":9007199254740993},"server":"subfleet","tool":"workflow_inspect"}`,
			`{"n":9007199254740993}`, "subfleet", "workflow_inspect", false,
		},
		{"native and nested error", `,"details":{"error":"denied"},"isError":true`, "denied", "", "", true},
		{"structured payload", `,"structuredContent":{"runs":[]}`, `{"runs":[]}`, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an executed tool with a numeric call ID.
			var turn Observation
			record := finalMessage(`{"role":"toolResult","toolCallId":17` + tc.fields + "}")

			// Act on its final message.
			progress, _ := turn.Observe(record, false)

			// Assert the result belongs to that call, not the turn answer.
			require.Len(t, progress, 1)
			require.Equal(t, execution.ToolResult, progress[0].Kind)
			require.Equal(t, "17", progress[0].ToolID)
			require.Equal(t, string(record.Message), progress[0].Text)
			require.Equal(t, tc.output, progress[0].ToolOutput)
			require.Equal(t, tc.server, progress[0].ToolServer)
			require.Equal(t, tc.tool, progress[0].Tool)
			require.Equal(t, tc.failed, progress[0].Failed)
			require.Empty(t, turn.Settle(nil).Settlement.Response)
		})
	}
}

// TestNestedEmptyResult keeps wire evidence separate from empty display output in both streams.
func TestNestedEmptyResult(t *testing.T) {
	t.Parallel()
	for _, managed := range []bool{false, true} {
		for _, failed := range []bool{false, true} {
			// Arrange a nested foreground call without a text payload.
			var turn Observation
			start, ok := framing.DecodeEnvelope(
				[]byte(
					`{"type":"tool_execution_start","toolCallId":"child","parentToolCallId":"script","toolName":"bash","args":{}}`,
				),
			)
			require.True(t, ok)
			turn.Observe(start, managed)
			end, ok := framing.DecodeEnvelope(
				[]byte(
					`{"type":"tool_execution_end","toolCallId":"child","parentToolCallId":"script","toolName":"bash",
					"result":{"content":[]}}`,
				),
			)
			require.True(t, ok)
			end.IsError = failed

			// Act on the terminal observation.
			progress, _ := turn.Observe(end, managed)

			// Assert empty output is terminal and does not display the native envelope.
			require.Len(t, progress, 1)
			require.Len(t, progress[0].NestedTools, 1)
			child := progress[0].NestedTools[0]
			require.True(t, child.Done)
			require.Equal(t, failed, child.Failed)
			require.JSONEq(t, `{"content":[]}`, child.Raw)
			require.Empty(t, child.Output)
		}
	}
}

// TestObservationDiscardsFailedAttemptText checks recovery and ordered block normalization.
func TestObservationDiscardsFailedAttemptText(t *testing.T) {
	t.Parallel()
	// Arrange an assistant failure with partial output and a later successful tool use.
	var turn Observation
	failed := finalMessage(`{"role":"assistant","stopReason":"error","errorMessage":"original failure\nmore",` +
		`"content":[{"type":"text","text":"partial"}]}`)
	recovered := finalMessage(`{"role":"assistant","stopReason":"toolUse",` +
		`"content":[{"type":"thinking","thinking":"progress"},{"type":"toolCall","id":"call","name":"read"}]}`)

	// Act on the failed attempt and assert its original diagnostic.
	turn.Observe(failed, false)
	require.EqualError(t, turn.failure, "original failure\nmore")

	// Act on the later successful attempt.
	progress, _ := turn.Observe(recovered, false)
	// Assert old text does not survive recovery and block order is retained.
	require.NoError(t, turn.failure)
	require.Empty(t, turn.text)
	require.Len(t, progress, 2)
	require.Equal(t, execution.Thinking, progress[0].Kind)
	require.Equal(t, execution.ToolCall, progress[1].Kind)
}

// TestDelegatedToolLifecycle verifies message-only tool identity, settlement and reset with reused IDs.
func TestDelegatedToolLifecycle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, server, tool string }{
		{"mcp__subfleet__workflow_exit", "subfleet", "workflow_exit"},
		{"mcp__other__workflow_exit", "other", "workflow_exit"},
		{"mcp____workflow_exit", "", "mcp____workflow_exit"},
		{"mcp__other__", "", "mcp__other__"},
		{"mcp__other__extra__workflow_exit", "", "mcp__other__extra__workflow_exit"},
		{"workflow_exit", "", "workflow_exit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an assistant call followed by Pi's final tool message without a repeated name.
			var turn Observation
			call := finalMessage(`{"role":"assistant","stopReason":"toolUse",` +
				`"content":[{"type":"toolCall","id":"reused","name":"` + tc.name + `","arguments":{"path":"notes.md"}}]}`)
			result := finalMessage(
				`{"role":"toolResult","toolCallId":"reused","content":[{"type":"text","text":"done"}]}`,
			)

			// Act and assert that both phases share the same identity and are emitted once.
			started, _ := turn.Observe(call, false)
			require.Len(t, started, 1)
			require.Equal(t, execution.ToolCall, started[0].Kind)
			require.Equal(t, "notes.md", started[0].Subject)
			finished, _ := turn.Observe(result, false)
			require.Len(t, finished, 1)
			require.Equal(t, execution.ToolResult, finished[0].Kind)
			for _, p := range []execution.Progress{started[0], finished[0]} {
				require.Equal(t, "reused", p.ToolID)
				require.Equal(t, tc.server, p.ToolServer)
				require.Equal(t, tc.tool, p.Tool)
			}
			duplicate, _ := turn.Observe(result, false)
			require.Empty(t, duplicate)

			// Act after a turn reset without repeating the original call.
			turn.Reset()
			finished, _ = turn.Observe(result, false)
			// Assert neither previous identity nor settled state was retained.
			require.Len(t, finished, 1)
			require.Empty(t, finished[0].ToolServer)
			require.Empty(t, finished[0].Tool)
		})
	}
}

// TestFailedAssistantToolClosure verifies that an unexecuted tool is closed with its original identity.
func TestFailedAssistantToolClosure(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"aborted", "error"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			// Arrange a failed assistant message containing an unexecuted MCP tool.
			var turn Observation
			record := finalMessage(`{"role":"assistant","stopReason":"` + reason + `",` +
				`"content":[{"type":"toolCall","id":"call","name":"mcp__subfleet__workflow_find"}]}`)

			// Act on the failed assistant message.
			progress, _ := turn.Observe(record, false)

			// Assert the synthetic failure closes the canonical pending call.
			require.Len(t, progress, 3)
			require.Equal(t, execution.ToolCall, progress[0].Kind)
			require.Equal(t, execution.ToolResult, progress[1].Kind)
			require.True(t, progress[1].Failed)
			for _, p := range progress[:2] {
				require.Equal(t, "call", p.ToolID)
				require.Equal(t, "subfleet", p.ToolServer)
				require.Equal(t, "workflow_find", p.Tool)
			}
		})
	}
}

// finalMessage wraps an assistant or tool result in Pi's final message event.
func finalMessage(body string) framing.Envelope {
	return framing.Envelope{
		ParentToolCallID: "",
		Entry:            nil,
		Type:             "message_end",
		ID:               "",
		Aborted:          nil,
		ExtensionPath:    "",
		Event:            "",
		Error:            "",
		Steering:         nil,
		FollowUp:         nil,
		Message:          jsontext.Value(body),
		Method:           "",
		NotifyType:       "",
		Update:           framing.AssistantUpdate{},
		ToolCallID:       "",
		ToolName:         "",
		Result:           nil,
		Args:             nil,
		IsError:          false,
	}
}

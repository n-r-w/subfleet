//go:build !integration

package settlement

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
)

// TestBackgroundLaunchReceipt verifies launch confirmation, duplicate suppression, and error handling in both modes.
func TestBackgroundLaunchReceipt(t *testing.T) {
	t.Parallel()
	for _, managed := range []bool{false, true} {
		for _, tc := range []struct {
			name, inner   string
			outer, failed bool
		}{
			{name: "omitted", inner: "", outer: false, failed: false},
			{name: "explicit false", inner: `,"isError":false`, outer: false, failed: false},
			{name: "outer error", inner: "", outer: true, failed: true},
			{name: "inner error", inner: `,"isError":true`, outer: false, failed: true},
		} {
			t.Run(fmt.Sprintf("managed=%t/%s", managed, tc.name), func(t *testing.T) {
				t.Parallel()
				// Arrange an observed tool invocation and a receipt-shaped execution result.
				var obs Observation
				observeBackgroundRecord(
					t,
					&obs,
					managed,
					`{"type":"tool_execution_start","toolCallId":"call","toolName":"bash"}`,
				)
				line := fmt.Sprintf(`{"type":"tool_execution_end","toolCallId":"call","toolName":"bash","isError":%t,`+
					`"result":{"structuredContent":{"backgrounded":true,"task_id":"task"}%s}}`, tc.outer, tc.inner)

				// Act by observing the execution end.
				progress := observeBackgroundRecord(t, &obs, managed, line)

				// Assert success remains pending, while a launch error is terminal.
				require.Len(t, progress, 1)
				p := progress[0]
				require.Equal(t, "call", p.ToolID)
				require.Equal(t, "bash", p.Tool)
				require.Equal(t, tc.failed, p.Failed)
				if tc.failed {
					require.Equal(t, execution.ToolResult, p.Kind)
					require.False(t, p.Background)
				} else {
					require.Equal(t, execution.ToolCall, p.Kind)
					require.True(t, p.Background)
					require.Empty(t, p.Text)
					require.Empty(t, p.ToolOutput)
				}

				// Act on the matching model-facing receipt and assert it emits no further result.
				require.Empty(t, observeBackgroundRecord(t, &obs, managed,
					`{"type":"message_end","message":{"role":"toolResult","toolCallId":"call","toolName":"bash"}}`))
			})
		}
	}
}

// TestBackgroundCompletionOutput verifies raw evidence, output precedence, terminal status, and orphan identity.
func TestBackgroundCompletionOutput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, details, content, want, tool string
		failed                             bool
	}{
		{
			name: "summary", details: `"status":"completed","summary":"summary","error":"error"`,
			content: `"fallback"`, want: "summary", tool: "bash", failed: false,
		},
		{
			name: "error", details: `"status":"failed","summary":"","error":"error"`,
			content: `"fallback"`, want: "error", tool: "bash", failed: true,
		},
		{
			name: "empty summary", details: `"status":"completed","summary":""`,
			content: `"fallback"`, want: "(no output)", tool: "bash", failed: false,
		},
		{
			name: "content string", details: `"status":"aborted","toolName":"command"`,
			content: `"fallback"`, want: "fallback", tool: "command", failed: true,
		},
		{
			name: "content blocks", details: `"status":"completed"`,
			content: `[{"type":"text","text":"one"},{"type":"image"},{"type":"text","text":"two"}]`,
			want:    "one\ntwo", tool: "bash", failed: false,
		},
		{
			name: "no text", details: `"status":"completed"`,
			content: `[{"type":"image"}]`, want: "(no output)", tool: "bash", failed: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a native completion without an observed launch.
			var obs Observation
			entry := fmt.Sprintf(`{"type":"custom_message","customType":"background-task-result",`+
				`"details":{"taskId":"task",%s},"content":%s}`, tc.details, tc.content)

			// Act by observing the committed entry.
			progress := observeBackgroundRecord(t, &obs, false, `{"type":"entry_appended","entry":`+entry+`}`)

			// Assert the orphan has its own identity without losing its wire evidence.
			require.Len(t, progress, 1)
			p := progress[0]
			require.Equal(t, execution.ToolResult, p.Kind)
			require.Equal(t, "background:task", p.ToolID)
			require.Equal(t, tc.tool, p.Tool)
			require.Equal(t, []byte(entry), []byte(p.Text))
			require.Equal(t, tc.want, p.ToolOutput)
			require.Equal(t, tc.failed, p.Failed)
		})
	}
}

// TestForegroundBashResult keeps normal bash completion on the existing stream-specific boundary.
func TestForegroundBashResult(t *testing.T) {
	t.Parallel()
	for _, managed := range []bool{false, true} {
		t.Run(fmt.Sprintf("managed=%t", managed), func(t *testing.T) {
			t.Parallel()
			// Arrange a foreground bash invocation with no launch receipt.
			var obs Observation
			observeBackgroundRecord(
				t,
				&obs,
				managed,
				`{"type":"tool_execution_start","toolCallId":"call","toolName":"bash"}`,
			)
			// Act on both native result notifications.
			executionEnd := observeBackgroundRecord(
				t,
				&obs,
				managed,
				`{"type":"tool_execution_end","toolCallId":"call",`+
					`"toolName":"bash","result":{"content":[{"type":"text","text":"done"}]}}`,
			)
			messageEnd := observeBackgroundRecord(
				t,
				&obs,
				managed,
				`{"type":"message_end","message":{"role":"toolResult",`+
					`"toolCallId":"call","toolName":"bash","content":[{"type":"text","text":"done"}]}}`,
			)

			// Assert each mode uses its original authority and returns one foreground result.
			result := executionEnd
			if managed {
				require.Empty(t, messageEnd)
			} else {
				require.Empty(t, executionEnd)
				result = messageEnd
			}
			require.Len(t, result, 1)
			require.Equal(t, execution.ToolResult, result[0].Kind)
			require.Equal(t, "done", result[0].ToolOutput)
			require.False(t, result[0].Background)
		})
	}
}

// TestBackgroundEntrySelection verifies only valid command completion entries produce progress.
func TestBackgroundEntrySelection(t *testing.T) {
	t.Parallel()
	// Arrange an observer and entries that are not valid command completions.
	var obs Observation
	for _, entry := range []string{
		`{"type":"custom_message","customType":"subfleet-subagent-result","details":{"taskId":"child"}}`,
		`{"type":"message","customType":"background-task-result","details":{"taskId":"task"}}`,
		`{"type":"custom_message","customType":"background-task-result","details":{"taskId":42}}`,
		`{"type":"custom_message","customType":"background-task-result","details":{"taskId":""}}`,
	} {
		// Act by observing an unrelated or invalid completion entry.
		progress := observeBackgroundRecord(t, &obs, false, `{"type":"entry_appended","entry":`+entry+`}`)
		// Assert no tool progress was generated.
		require.Empty(t, progress)
	}
}

// observeBackgroundRecord passes a native frame through decoding and observation.
func observeBackgroundRecord(t *testing.T, obs *Observation, managed bool, line string) []execution.Progress {
	t.Helper()
	record, ok := framing.DecodeEnvelope([]byte(line))
	require.True(t, ok)
	progress, _ := obs.Observe(record, managed)
	return progress
}

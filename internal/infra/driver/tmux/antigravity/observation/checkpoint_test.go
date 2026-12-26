//go:build !integration

package observation

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestPlannerToolArguments checks that both MCP transports preserve tool-owned keys.
func TestPlannerToolArguments(t *testing.T) {
	t.Parallel()

	// Arrange conflicting keys and a native-looking alias owned by the tool.
	args := map[string]any{"command": "A", "command_line": "B", "exitCode": 0}
	wrapper := map[string]any{"ServerName": "foreign", "ToolName": "find", "Arguments": args}

	// Act on eager and wrapped planner calls.
	_, _, _, eager, _ := plannerTool("mcp_foreign_find", args)
	_, _, _, lazy, _ := plannerTool("MCP Tool find", wrapper)

	// Assert each representation keeps the complete original input.
	want := map[string]any{"command": "A", "command_line": "B", "exitCode": 0}
	require.Equal(t, want, eager)
	require.Equal(t, want, lazy)

	// Act on an eager dispatch tool whose input describes another tool.
	dispatch := map[string]any{"ToolName": "find", "Arguments": args, "dry_run": true}
	_, tool, _, input, _ := plannerTool("mcp_foreign_dispatch", dispatch)

	// Assert the nested invocation is data, not the outer call's transport.
	require.Equal(t, "mcp_foreign_dispatch", tool)
	require.Equal(t, dispatch, input)
}

// TestStepIndexedToolTrackingAndBackgroundLifecycle verifies SCN.07 and SCN.08 correlation rules.
func TestStepIndexedToolTrackingAndBackgroundLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a checkpoint that receives a backgrounded command followed by out-of-order foreground calls.
	var c checkpoint
	var progress []execution.Progress

	// Act by emitting a lazy MCP call at step 36 that transitions to background at step 37.
	_, err := c.applyRecord(recordBody{
		StepIndex: new(int64(36)),
		Type:      "PLANNER_RESPONSE",
		Source:    "MODEL",
		Thinking:  "",
		Content:   nil,
		Error:     nil,
		Status:    "DONE",
		Calls: []struct {
			Name string         `json:"name"`
			Args jsontext.Value `json:"args"`
		}{
			{Name: "call_mcp_tool", Args: jsontext.Value(`{"ServerName":"subfleet","ToolName":"workflow_inspect",` +
				`"Arguments":{"toolSummary":"Inspect workflow"}}`)},
		},
	}, 100, &progress)
	require.NoError(t, err)

	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(37)),
		Type:      "GENERIC",
		Source:    "MODEL",
		Thinking:  "",
		Content: jsontext.Value(
			`"Tool is running as a background task with task id: conv-1/task-37\nLogs: /tmp/t.log"`,
		),
		Error:  nil,
		Status: "RUNNING",
		Calls:  nil,
	}, 200, &progress)
	require.NoError(t, err)

	// Assert the backgrounded call left PendingCalls, entered BackgroundTasks, and emitted no premature ToolResult.
	require.Empty(t, c.PendingCalls)
	require.Len(t, c.BackgroundTasks, 1)
	require.Equal(t, "conv-1/task-37", c.BackgroundTasks[0].TaskID)
	require.Equal(t, "100:0", c.BackgroundTasks[0].ToolID)
	require.Len(t, progress, 2)
	require.Equal(t, execution.ToolCall, progress[0].Kind)
	require.Equal(t, "subfleet", progress[0].ToolServer)
	require.Equal(t, "workflow_inspect", progress[0].Tool)
	require.Equal(t, map[string]any{"toolSummary": "Inspect workflow"}, progress[0].Args)
	require.Equal(t, "Inspect workflow", progress[0].Subject)
	require.Equal(t, execution.ToolCall, progress[1].Kind)
	require.True(t, progress[1].Background)
	require.Equal(t, progress[0].ToolID, progress[1].ToolID)
	require.Equal(t, progress[0].ToolServer, progress[1].ToolServer)
	require.Equal(t, progress[0].Tool, progress[1].Tool)
	require.Empty(t, progress[1].Text)

	// Act by emitting two parallel foreground calls at step 38 whose GENERIC records arrive out of order (40 before 39).
	progress = nil
	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(38)),
		Type:      "PLANNER_RESPONSE",
		Source:    "MODEL",
		Thinking:  "",
		Content:   nil,
		Error:     nil,
		Status:    "DONE",
		Calls: []struct {
			Name string         `json:"name"`
			Args jsontext.Value `json:"args"`
		}{
			{
				Name: "call_mcp_tool",
				Args: jsontext.Value(`{"ServerName":"pi-workflows","ToolName":"mcp_pi-workflows_workflow_transition",` +
					`"Arguments":{"to":"verify"}}`),
			},
			{Name: "read_file", Args: jsontext.Value(`{"Path":"missing.go"}`)},
			{Name: "run_command", Args: jsontext.Value(`{"CommandLine":"halted"}`)},
		},
	}, 300, &progress)
	require.NoError(t, err)

	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(40)),
		Type:      "GENERIC",
		Source:    "MODEL",
		Thinking:  "",
		Content:   nil,
		Error:     jsontext.Value(`"file does not exist"`),
		Status:    "ERROR",
		Calls:     nil,
	}, 400, &progress)
	require.NoError(t, err)

	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(39)),
		Type:      "GENERIC",
		Source:    "MODEL",
		Thinking:  "",
		Content:   jsontext.Value(`"stage advanced"`),
		Error:     nil,
		Status:    "DONE",
		Calls:     nil,
	}, 500, &progress)
	require.NoError(t, err)

	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(41)),
		Type:      "GENERIC",
		Source:    "MODEL",
		Thinking:  "",
		Content:   nil,
		Error:     nil,
		Status:    "CANCELED",
		Calls:     nil,
	}, 600, &progress)
	require.NoError(t, err)

	// Assert the foreign wrapper supplies explicit identity and each result pairs to its exact tool_id.
	require.Equal(t, execution.ToolCall, progress[0].Kind)
	require.Equal(t, "pi-workflows", progress[0].ToolServer)
	require.Equal(t, "workflow_transition", progress[0].Tool)
	require.Equal(t, map[string]any{"to": "verify"}, progress[0].Args)
	var results []execution.Progress
	for _, p := range progress {
		if p.Kind == execution.ToolResult {
			results = append(results, p)
		}
	}
	require.Len(t, results, 3)
	require.Equal(t, "300:1", results[0].ToolID)
	require.True(t, results[0].Failed)
	require.Equal(t, "file does not exist", results[0].Text)
	require.Equal(t, "300:0", results[1].ToolID)
	require.False(t, results[1].Failed)
	require.Equal(t, "stage advanced", results[1].Text)
	require.Equal(t, "pi-workflows", results[1].ToolServer)
	require.Equal(t, "workflow_transition", results[1].Tool)
	require.Equal(t, "300:2", results[2].ToolID)
	require.True(t, results[2].Failed)
	require.Equal(t, "CANCELED", results[2].Text)
	require.Empty(t, c.PendingCalls)

	// Act by delivering a "still running" SYSTEM_MESSAGE notice (must not close) followed by a failed completion notice.
	progress = nil
	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(42)),
		Type:      "SYSTEM_MESSAGE",
		Source:    "SYSTEM",
		Thinking:  "",
		Content: jsontext.Value(
			`"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-06T18:00:00Z sender=conv-1/task-37 ` +
				`priority=MESSAGE_PRIORITY_HIGH content=Task id \"conv-1/task-37\" is still running.\n</SYSTEM_MESSAGE>"`,
		),
		Error:  nil,
		Status: "DONE",
		Calls:  nil,
	}, 700, &progress)
	require.NoError(t, err)
	require.Empty(t, progress)
	require.Len(t, c.BackgroundTasks, 1)

	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(43)),
		Type:      "SYSTEM_MESSAGE",
		Source:    "SYSTEM",
		Thinking:  "",
		Content: jsontext.Value(
			`"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-06T18:01:00Z sender=conv-1/task-37 ` +
				`priority=MESSAGE_PRIORITY_HIGH content=Task id \"conv-1/task-37\" finished with result:\n` +
				`Command exited with code 2.\nbuild failed: original detail  \n</SYSTEM_MESSAGE>"`,
		),
		Error:  nil,
		Status: "DONE",
		Calls:  nil,
	}, 800, &progress)
	require.NoError(t, err)

	// Assert the background task is closed with Failed=true and exit-code text.
	require.Empty(t, c.BackgroundTasks)
	require.Len(t, progress, 1)
	require.Equal(t, execution.ToolResult, progress[0].Kind)
	require.Equal(t, "100:0", progress[0].ToolID)
	require.True(t, progress[0].Failed)
	require.Equal(t, "subfleet", progress[0].ToolServer)
	require.Equal(t, "workflow_inspect", progress[0].Tool)
	require.Contains(t, progress[0].Text, "code 2")
	require.Contains(t, progress[0].Text, "build failed: original detail  ")
}

// TestBackgroundTaskKillBulkStopAndSettlementClosing verifies manage_task kill, bulk stop, and settlement closing.
func TestBackgroundTaskKillBulkStopAndSettlementClosing(t *testing.T) {
	t.Parallel()

	// Arrange two active background tasks and one unresolved foreground call.
	var c checkpoint
	var progress []execution.Progress
	c.BackgroundTasks = []backgroundTask{
		{TaskID: "conv-1/task-10", ToolID: "10:0", ToolServer: "subfleet", Tool: "workflow_inspect"},
		{TaskID: "conv-1/task-11", ToolID: "11:0", ToolServer: "pi-workflows", Tool: "workflow_transition"},
	}

	// Act by emitting manage_task(Action=kill, TaskId=task-10) and its DONE record.
	_, err := c.applyRecord(recordBody{
		StepIndex: new(int64(20)),
		Type:      "PLANNER_RESPONSE",
		Source:    "MODEL",
		Thinking:  "",
		Content:   nil,
		Error:     nil,
		Status:    "DONE",
		Calls: []struct {
			Name string         `json:"name"`
			Args jsontext.Value `json:"args"`
		}{
			{Name: "manage_task", Args: jsontext.Value(`{"Action":"kill","TaskId":"task-10"}`)},
		},
	}, 1000, &progress)
	require.NoError(t, err)

	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(21)),
		Type:      "GENERIC",
		Source:    "MODEL",
		Thinking:  "",
		Content:   jsontext.Value(`"killed"`),
		Error:     nil,
		Status:    "DONE",
		Calls:     nil,
	}, 1100, &progress)
	require.NoError(t, err)

	// Assert task-10 closed by suffix match while task-11 stays active.
	require.Len(t, c.BackgroundTasks, 1)
	require.Equal(t, "conv-1/task-11", c.BackgroundTasks[0].TaskID)
	require.Len(t, progress, 3)
	require.Equal(t, execution.ToolResult, progress[1].Kind)
	require.Equal(t, "1000:0", progress[1].ToolID)
	require.Equal(t, "manage_task", progress[1].Tool)
	require.Equal(t, execution.ToolResult, progress[2].Kind)
	require.Equal(t, "10:0", progress[2].ToolID)
	require.Equal(t, "subfleet", progress[2].ToolServer)
	require.Equal(t, "workflow_inspect", progress[2].Tool)

	// Act by interrupting without summary Progressed while task-11 is still in BackgroundTasks.
	c.PendingCalls = []pendingCall{{
		ToolID: "99:0", ToolServer: "", Tool: "read_file", StepIndex: new(int64(50)), KillTaskID: "", MCP: false,
	}}
	c.Interrupted = true
	res, ok := c.settle(true).Get()

	// Assert active background tasks count as interrupted progress and emit closing ToolResult without mutating state.
	require.True(t, ok)
	require.True(t, res.Stopped)
	require.Len(t, res.Progress, 1)
	require.Equal(t, execution.ToolResult, res.Progress[0].Kind)
	require.Equal(t, "11:0", res.Progress[0].ToolID)
	require.Equal(t, "pi-workflows", res.Progress[0].ToolServer)
	require.Equal(t, "workflow_transition", res.Progress[0].Tool)
	require.False(t, res.Progress[0].Failed)
	require.Len(t, c.BackgroundTasks, 1)

	// Act by receiving a bulk tasks-stopped SYSTEM_MESSAGE.
	progress = nil
	_, err = c.applyRecord(recordBody{
		StepIndex: new(int64(22)),
		Type:      "SYSTEM_MESSAGE",
		Source:    "SYSTEM",
		Thinking:  "",
		Content: jsontext.Value(
			`"[Message] timestamp=2026-12-06T18:02:00Z sender=system priority=MESSAGE_PRIORITY_HIGH ` +
				`content=[Notice] All your subagents and background tasks have been stopped."`,
		),
		Error:  nil,
		Status: "DONE",
		Calls:  nil,
	}, 1200, &progress)
	require.NoError(t, err)

	// Assert the bulk stop closes all remaining background tasks.
	require.Empty(t, c.BackgroundTasks)
	require.Len(t, progress, 1)
	require.Equal(t, "11:0", progress[0].ToolID)
	require.Equal(t, "pi-workflows", progress[0].ToolServer)
	require.Equal(t, "workflow_transition", progress[0].Tool)
}

// TestFailureClassificationAndFormatting verifies poisoned-session and VALIDATION_REQUIRED formatting rules.
func TestFailureClassificationAndFormatting(t *testing.T) {
	t.Parallel()

	// Act by formatting a poisoned-session diagnostic.
	poisonedMsg, poisonedNonRes := formatFailureDiagnostic(
		"Agent execution terminated: INVALID_THINKING_SIGNATURE",
		[]string{"Agent execution terminated: INVALID_THINKING_SIGNATURE"},
		"",
		"",
	)
	// Assert it is classified as non-resumable with guidance.
	require.True(t, poisonedNonRes)
	require.Contains(t, poisonedMsg, "INVALID_THINKING_SIGNATURE")
	require.Contains(t, poisonedMsg, "cannot be resumed")

	// Act by formatting an account-verification diagnostic with a verification URL.
	verifyMsg, verifyNonRes := formatFailureDiagnostic(
		"Request failed: VALIDATION_REQUIRED",
		[]string{"Request failed: VALIDATION_REQUIRED"},
		"https://accounts.google.com/verify?t=1",
		"",
	)
	// Assert it remains resumable and appends the verification URL.
	require.False(t, verifyNonRes)
	require.Contains(t, verifyMsg, "Request failed: VALIDATION_REQUIRED")
	require.Contains(t, verifyMsg, "Verification URL: https://accounts.google.com/verify?t=1")
	require.NotContains(t, verifyMsg, "cannot be resumed")
}

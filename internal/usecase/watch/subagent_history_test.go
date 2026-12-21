//go:build !integration

package watch

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

func testSubagentEvent(
	seq int64,
	kind execution.OutputKind,
	tool, toolID, subject, text string,
	args map[string]any,
	isError mo.Option[bool],
) execution.HistoryEvent {
	facts := testToolFacts(kind, tool, toolID, subject, text, args, isError)
	if tool != "git_init" {
		facts.ToolServer = mo.Some("subfleet")
	}
	return execution.HistoryEvent{
		SessionID:    "orch-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         execution.Output,
		CreatedAt:    time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC),
		Facts:        facts,
	}
}

// TestSubagentInitRendering checks init across in-progress, ready, failed, collapsed, and expanded states,
// and ensures unrelated *_init tools do not match while workflow_* calls hide orchestrator_token.
func TestSubagentInitRendering(t *testing.T) {
	t.Parallel()

	// Arrange an in-progress init call.
	var h history
	const token = "sfo_a1b2c3d4e5f60718"
	call := testSubagentEvent(1, execution.ToolCall, "init", "c-init", "", "", nil, mo.None[bool]())

	// Act by rendering the pending call.
	h.Apply(&call)
	pending := renderTestHistory(t, &h, 100, false)

	// Assert pending heading omits mcp_subfleet_ prefix and shows initializing state.
	require.Contains(t, pending, "◆  init · initializing…")
	require.NotContains(t, pending, "mcp_subfleet_")

	// Act by settling with an orchestrator_token payload and rendering both modes.
	res := testSubagentEvent(
		2,
		execution.ToolResult,
		"init",
		"c-init",
		"",
		`{"orchestrator_token":"`+token+`"}`,
		nil,
		mo.None[bool](),
	)
	h.Apply(&res)
	collapsed := renderTestHistory(t, &h, 100, false)
	expanded := renderTestHistory(t, &h, 100, true)

	// Assert ready state is shown and orchestrator_token is never leaked.
	require.Contains(t, collapsed, "◆  init · ready")
	require.NotContains(t, collapsed, token)
	require.NotContains(t, collapsed, "orchestrator_token")
	require.Contains(t, expanded, "◆  init · ready")
	require.Contains(t, expanded, "Status: ready")
	require.NotContains(t, expanded, token)
	require.NotContains(t, expanded, "orchestrator_token")

	// Arrange an init call returning subagents and workflows alongside orchestrator_token.
	var richHist history
	richCall := testSubagentEvent(1, execution.ToolCall, "init", "c-rich", "", "", nil, mo.None[bool]())
	richRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"init",
		"c-rich",
		"",
		`{"orchestrator_token":"`+token+`",`+
			`"subagents":[{"name":"analyst","description":"Analyzes code"},`+
			`{"name":"reviewer","description":"Reviews changes"}],`+
			`"workflows":[{"id":"design","description":"Design"},`+
			`{"id":"review","description":"Review"}]}`,
		nil,
		mo.None[bool](),
	)

	// Act by applying and rendering both modes.
	richHist.Apply(&richCall)
	richHist.Apply(&richRes)
	richCollapsed := renderTestHistory(t, &richHist, 100, false)
	richExpanded := renderTestHistory(t, &richHist, 100, true)

	// Assert collapsed view stays compact without raw JSON or token, while expanded view lists roles and workflows.
	require.Contains(t, richCollapsed, "◆  init · ready")
	require.NotContains(t, richCollapsed, token)
	require.NotContains(t, richCollapsed, "orchestrator_token")
	require.NotContains(t, richCollapsed, `"subagents"`)
	require.NotContains(t, richCollapsed, `"workflows"`)
	require.Contains(t, richExpanded, "◆  init · ready")
	require.Contains(t, richExpanded, "Status: ready")
	require.Contains(t, richExpanded, "Subagents: analyst, reviewer")
	require.Contains(t, richExpanded, "Workflows: design, review")
	require.NotContains(t, richExpanded, token)
	require.NotContains(t, richExpanded, "orchestrator_token")

	// Arrange a failed init call.
	var failedHist history
	failCall := testSubagentEvent(1, execution.ToolCall, "init", "c-fail", "", "", nil, mo.None[bool]())
	failRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"init",
		"c-fail",
		"",
		`{"error":"delegation disabled"}`,
		nil,
		mo.Some(true),
	)

	// Act by applying and rendering both modes.
	failedHist.Apply(&failCall)
	failedHist.Apply(&failRes)
	failedCollapsed := renderTestHistory(t, &failedHist, 100, false)
	failedExpanded := renderTestHistory(t, &failedHist, 100, true)

	// Assert failure heading and unwrapped error message are visible in both modes.
	require.Contains(t, failedCollapsed, "◆  init · failed")
	require.Contains(t, failedCollapsed, "delegation disabled")
	require.NotContains(t, failedCollapsed, `{"error":`)
	require.Contains(t, failedExpanded, "Error: delegation disabled")

	// Arrange an unrelated git_init tool call and a workflow_activate call carrying orchestrator_token.
	var otherHist history
	gitInit := testSubagentEvent(1, execution.ToolCall, "git_init", "c-git", "", "", nil, mo.None[bool]())
	wfCall := testSubagentEvent(
		2,
		execution.ToolCall,
		"workflow_activate",
		"c-wf",
		"",
		"",
		map[string]any{
			"orchestrator_token": token,
			"workflow_id":        "review",
			"description":        "Check auth",
			"Arguments": map[string]any{
				"orchestrator_token": token,
				"workflow_id":        "review",
			},
		},
		mo.None[bool](),
	)

	// Act by rendering with expanded tool arguments (p).
	otherHist.Apply(&gitInit)
	otherHist.Apply(&wfCall)
	otherExpanded := renderTestHistory(t, &otherHist, 100, true)

	// Assert git_init stays a normal tool call and orchestrator_token is hidden in workflow_* args.
	require.Contains(t, otherExpanded, "○  git_init")
	require.NotContains(t, otherExpanded, "◆  init")
	require.Contains(t, otherExpanded, "workflow_id: review")
	require.Contains(t, otherExpanded, "description: Check auth")
	require.NotContains(t, otherExpanded, token)
	require.NotContains(t, otherExpanded, "orchestrator_token")
}

// TestSubagentListRendering checks subagent_list role summaries, empty lists, expanded descriptions, and failures.
func TestSubagentListRendering(t *testing.T) {
	t.Parallel()

	// Arrange an in-progress subagent_list call with an orchestrator_token argument.
	var h history
	const token = "sfo_list_token"
	args := map[string]any{"orchestrator_token": token}
	call := testSubagentEvent(
		1,
		execution.ToolCall,
		"subagent_list",
		"c-list",
		"",
		"",
		args,
		mo.None[bool](),
	)

	// Act by rendering pending state.
	h.Apply(&call)
	pending := renderTestHistory(t, &h, 100, false)

	// Assert clean heading without token.
	require.Contains(t, pending, "◆  subagent_list")
	require.NotContains(t, pending, token)

	// Act by settling with three available roles.
	res := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_list",
		"c-list",
		"",
		`{"subagents":[`+
			`{"name":"analyst","description":"Inspect architecture"},`+
			`{"name":"coder","description":"Write Go code"},`+
			`{"name":"extractor","description":"Gather facts"}]}`,
		nil,
		mo.None[bool](),
	)
	h.Apply(&res)
	collapsed := renderTestHistory(t, &h, 100, false)
	expanded := renderTestHistory(t, &h, 100, true)

	// Assert collapsed lists role names and expanded lists structured descriptions without token or raw JSON.
	require.Contains(t, collapsed, "◆  subagent_list · analyst, coder, extractor")
	require.NotContains(t, collapsed, token)
	require.Contains(t, expanded, "analyst: Inspect architecture")
	require.Contains(t, expanded, "coder: Write Go code")
	require.Contains(t, expanded, "extractor: Gather facts")
	require.NotContains(t, expanded, `"subagents"`)
	require.NotContains(t, expanded, token)

	// Arrange empty role list and failed call.
	var emptyHist history
	emptyRes := testSubagentEvent(
		1,
		execution.ToolResult,
		"subagent_list",
		"c-empty",
		"",
		`{"subagents":[]}`,
		args,
		mo.None[bool](),
	)
	failRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_list",
		"c-err",
		"",
		`unauthorized`,
		args,
		mo.Some(true),
	)

	// Act by applying both result-only events.
	emptyHist.Apply(&emptyRes)
	emptyHist.Apply(&failRes)
	collapsedEmpty := renderTestHistory(t, &emptyHist, 100, false)
	expandedEmpty := renderTestHistory(t, &emptyHist, 100, true)

	// Assert empty list and plain-text error rendering.
	require.Contains(t, collapsedEmpty, "◆  subagent_list · none")
	require.Contains(t, collapsedEmpty, "◆  subagent_list · failed")
	require.Contains(t, collapsedEmpty, "unauthorized")
	require.Contains(t, expandedEmpty, "No subagents available")
}

// TestSubagentStartRendering checks subagent_start pending, completed, expanded, and failed cards.
func TestSubagentStartRendering(t *testing.T) {
	t.Parallel()

	// Arrange a subagent_start call with description, cwd, multiline prompt, and orchestrator_token.
	var h history
	const token = "sfo_start_token"
	args := map[string]any{
		"orchestrator_token": token,
		"subagent":           "extractor",
		"description":        "List files and their sizes in scripts/ with one command",
		"cwd":                "/home/dev/project",
		"prompt":             "Inspect scripts/\nReport file names and byte sizes.",
	}
	call := testSubagentEvent(
		1,
		execution.ToolCall,
		"subagent_start",
		"c-start",
		"",
		"",
		args,
		mo.None[bool](),
	)

	// Act by rendering before session_id is returned.
	h.Apply(&call)
	pending := renderTestHistory(t, &h, 120, false)

	// Assert pending heading shows role without session_id and description preview below.
	require.Contains(t, pending, "◆  subagent_start · extractor")
	require.NotContains(t, pending, "(sf-1)")
	require.Contains(t, pending, "List files and their sizes in scripts/ with one command")
	require.NotContains(t, pending, token)
	require.NotContains(t, pending, "/home/dev/project")

	// Act by settling with session_id sf-1 and rendering both modes.
	res := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_start",
		"c-start",
		"",
		`{"session_id":"sf-1"}`,
		nil,
		mo.None[bool](),
	)
	h.Apply(&res)
	collapsed := renderTestHistory(t, &h, 120, false)
	expanded := renderTestHistory(t, &h, 120, true)

	// Assert collapsed shows role + session_id and description; expanded shows structured fields without token.
	require.Contains(t, collapsed, "◆  subagent_start · extractor (sf-1)")
	require.Contains(t, collapsed, "List files and their sizes in scripts/ with one command")
	require.NotContains(t, collapsed, token)
	require.Contains(t, expanded, "Subagent: extractor")
	require.Contains(t, expanded, "Session: sf-1")
	require.Contains(t, expanded, "Description: List files and their sizes in scripts/ with one command")
	require.Contains(t, expanded, "CWD: /home/dev/project")
	require.Contains(t, expanded, "Prompt:")
	require.Contains(t, expanded, "Inspect scripts/")
	require.Contains(t, expanded, "Report file names and byte sizes.")
	require.NotContains(t, expanded, token)

	// Arrange a failed start call.
	var failHist history
	failCall := testSubagentEvent(1, execution.ToolCall, "subagent_start", "c-fail", "", "", args, mo.None[bool]())
	failRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_start",
		"c-fail",
		"",
		`{"error":"unknown subagent role"}`,
		nil,
		mo.Some(true),
	)

	// Act by applying and rendering collapsed.
	failHist.Apply(&failCall)
	failHist.Apply(&failRes)
	failed := renderTestHistory(t, &failHist, 120, false)

	// Assert failure status and error message are prominent.
	require.Contains(t, failed, "◆  subagent_start · extractor · failed")
	require.Contains(t, failed, "unknown subagent role")
}

// TestSubagentSendAndStopRoleEnrichment checks role enrichment from subagent_start and fallback when unknown.
func TestSubagentSendAndStopRoleEnrichment(t *testing.T) {
	t.Parallel()

	// Arrange a history with a completed subagent_start for sf-1 (extractor), followed by send and stop.
	var h history
	const token = "sfo_send_stop_token"
	startCall := testSubagentEvent(1, execution.ToolCall, "subagent_start", "c-start", "", "", map[string]any{
		"orchestrator_token": token,
		"subagent":           "extractor",
		"description":        "Check scripts",
	}, mo.None[bool]())
	startRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_start",
		"c-start",
		"",
		`{"session_id":"sf-1"}`,
		nil,
		mo.None[bool](),
	)
	sendCall := testSubagentEvent(
		3,
		execution.ToolCall,
		"subagent_send",
		"c-send",
		"",
		"",
		map[string]any{
			"orchestrator_token": token,
			"session_id":         "sf-1",
			"message":            "Include hidden files too\nSort by size descending",
		},
		mo.None[bool](),
	)
	sendRes := testSubagentEvent(
		4,
		execution.ToolResult,
		"subagent_send",
		"c-send",
		"",
		`{}`,
		nil,
		mo.None[bool](),
	)
	stopCall := testSubagentEvent(5, execution.ToolCall, "subagent_stop", "c-stop", "", "", map[string]any{
		"orchestrator_token": token,
		"session_id":         "sf-1",
	}, mo.None[bool]())
	stopRes := testSubagentEvent(
		6,
		execution.ToolResult,
		"subagent_stop",
		"c-stop",
		"",
		`{"outcome":"stopped"}`,
		nil,
		mo.None[bool](),
	)

	// Act by replaying and rendering collapsed and expanded views.
	for _, ev := range []execution.HistoryEvent{startCall, startRes, sendCall, sendRes, stopCall, stopRes} {
		h.Apply(&ev)
	}
	collapsed := renderTestHistory(t, &h, 120, false)
	expanded := renderTestHistory(t, &h, 120, true)

	// Assert role enrichment appears on send and stop, first line appears in collapsed send, and full text in expanded.
	require.Contains(t, collapsed, "◆  subagent_send · sf-1 (extractor)")
	require.Contains(t, collapsed, "Include hidden files too")
	require.NotContains(t, collapsed, "Sort by size descending")
	require.Contains(t, collapsed, "◆  subagent_stop · sf-1 (extractor)")
	require.NotContains(t, collapsed, token)

	require.Contains(t, expanded, "Session: sf-1 (extractor)")
	require.Contains(t, expanded, "Message:")
	require.Contains(t, expanded, "Include hidden files too")
	require.Contains(t, expanded, "Sort by size descending")
	require.Contains(t, expanded, "Outcome: stopped")
	require.NotContains(t, expanded, token)

	// Arrange send and stop for a session without a known role, plus a failed stop.
	var unknownHist history
	unknownSend := testSubagentEvent(1, execution.ToolCall, "subagent_send", "u-1", "", "", map[string]any{
		"session_id": "sf-9",
		"message":    "Ping",
	}, mo.None[bool]())
	unknownStop := testSubagentEvent(2, execution.ToolCall, "subagent_stop", "u-2", "", "", map[string]any{
		"session_id": "sf-9",
	}, mo.None[bool]())
	unknownStopFail := testSubagentEvent(
		3,
		execution.ToolResult,
		"subagent_stop",
		"u-2",
		"",
		`{"error":"session not found"}`,
		nil,
		mo.Some(true),
	)

	// Act by rendering the unknown-role history.
	unknownHist.Apply(&unknownSend)
	unknownHist.Apply(&unknownStop)
	unknownHist.Apply(&unknownStopFail)
	out := renderTestHistory(t, &unknownHist, 120, false)

	// Assert clean session_id rendering without empty parens and visible failure.
	require.Contains(t, out, "◆  subagent_send · sf-9")
	require.NotContains(t, out, "sf-9 ()")
	require.Contains(t, out, "◆  subagent_stop · sf-9 · failed")
	require.Contains(t, out, "session not found")
}

// TestSubagentWaitRendering checks waiting, completed, timed out, multi-session, expanded, and failed wait cards.
func TestSubagentWaitRendering(t *testing.T) {
	t.Parallel()

	// Arrange a multi-session wait in progress without known roles.
	var h history
	const token = "sfo_wait_token"
	args := map[string]any{
		"orchestrator_token": token,
		"session_ids":        []any{"sf-1", "sf-2"},
		"mode":               "all",
		"timeout_seconds":    float64(120),
	}
	call := testSubagentEvent(
		1,
		execution.ToolCall,
		"subagent_wait",
		"c-wait",
		"",
		"",
		args,
		mo.None[bool](),
	)

	// Act by rendering pending wait.
	h.Apply(&call)
	pending := renderTestHistory(t, &h, 120, false)

	// Assert pending wait lists both session IDs with waiting marker.
	require.Contains(t, pending, "◆  subagent_wait · sf-1, sf-2 (waiting…)")
	require.NotContains(t, pending, token)

	// Act by settling with mixed completed/failed outcomes and multiline response text.
	res := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_wait",
		"c-wait",
		"",
		`{"results":[`+
			`{"session_id":"sf-1","outcome":"completed","response":"line one\nline two"},`+
			`{"session_id":"sf-2","outcome":"stopped","stopped_by":"user"}]}`,
		nil,
		mo.None[bool](),
	)
	h.Apply(&res)
	collapsed := renderTestHistory(t, &h, 120, false)
	expanded := renderTestHistory(t, &h, 120, true)

	// Assert both views attribute the stop; expanded shows timeout and clean response text.
	require.Contains(t, collapsed, "◆  subagent_wait · sf-1: completed, sf-2: stopped by user")
	require.NotContains(t, collapsed, "line one")
	require.Contains(t, expanded, "Sessions: sf-1, sf-2")
	require.NotContains(t, expanded, "Mode:")
	require.Contains(t, expanded, "Timeout: 120s")
	require.Contains(t, expanded, "sf-1: completed")
	require.Contains(t, expanded, "line one")
	require.Contains(t, expanded, "line two")
	require.Contains(t, expanded, "sf-2: stopped by user")
	require.NotContains(t, expanded, `\n`)
	require.NotContains(t, expanded, token)

	// Arrange a timed-out wait and a failed wait.
	var extraHist history
	timeoutCall := testSubagentEvent(1, execution.ToolCall, "subagent_wait", "w-to", "", "", map[string]any{
		"session_ids": []any{"sf-3", "sf-4"},
	}, mo.None[bool]())
	timeoutRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_wait",
		"w-to",
		"",
		`{"timed_out":true,"results":[],"inactive_session_ids":["sf-3"],"notice":"mcp-only"}`,
		nil,
		mo.None[bool](),
	)
	failCall := testSubagentEvent(3, execution.ToolCall, "subagent_wait", "w-err", "", "", map[string]any{
		"session_ids": []any{"sf-4"},
	}, mo.None[bool]())
	failRes := testSubagentEvent(
		4,
		execution.ToolResult,
		"subagent_wait",
		"w-err",
		"",
		`{"error":"invalid session_id"}`,
		nil,
		mo.Some(true),
	)

	// Act by applying and rendering both modes.
	for _, ev := range []execution.HistoryEvent{timeoutCall, timeoutRes, failCall, failRes} {
		extraHist.Apply(&ev)
	}
	extraCollapsed := renderTestHistory(t, &extraHist, 120, false)
	extraExpanded := renderTestHistory(t, &extraHist, 120, true)

	// Assert timed out and failed states are explicitly surfaced.
	require.Contains(t, extraCollapsed, "◆  subagent_wait · timed out · inactive: sf-3")
	require.Contains(t, extraExpanded, "Timed out: yes")
	require.Contains(t, extraExpanded, "Inactive: sf-3")
	require.NotContains(t, extraExpanded, "mcp-only")
	require.Contains(t, extraCollapsed, "◆  subagent_wait · sf-4 · failed")
	require.Contains(t, extraCollapsed, "invalid session_id")
}

// TestSubagentWaitActivityRendering checks the collapsed summary and expanded fields for wait activity states.
func TestSubagentWaitActivityRendering(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, payload, summary, outcome, inactive, answer string
	}{
		{
			name: "incremental", payload: `{"results":[{"session_id":"sf-1","outcome":"completed","response":"answer"}]}`,
			summary: "coder: completed", outcome: "coder: completed", inactive: "", answer: "answer",
		},
		{
			name: "mixed", payload: `{"results":[{"session_id":"sf-1","outcome":"completed","response":"answer"}],` +
				`"inactive_session_ids":["sf-2"],"notice":"mcp-only"}`,
			summary: "coder: completed · inactive: investigator", outcome: "coder: completed",
			inactive: "investigator", answer: "answer",
		},
		{
			name: "all inactive", payload: `{"results":[],"inactive_session_ids":["sf-2"],"notice":"mcp-only"}`,
			summary: "investigator: inactive", outcome: "", inactive: "investigator", answer: "",
		},
		{
			name: "mixed timeout", payload: `{"timed_out":true,"results":[],` +
				`"inactive_session_ids":["sf-2"],"notice":"mcp-only"}`,
			summary: "timed out · inactive: investigator", outcome: "", inactive: "investigator", answer: "",
		},
		{
			name: "operator stop", payload: `{"results":[{"session_id":"sf-1","outcome":"stopped","stopped_by":"user"}]}`,
			summary: "coder: stopped by user", outcome: "coder: stopped by user", inactive: "", answer: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a status observation that teaches the roles and an invocation with historical mode metadata.
			var h history
			status := testSubagentEvent(1, execution.ToolResult, "subagent_status", "status", "",
				`{"sessions":[{"session_id":"sf-1","subagent":"coder"},`+
					`{"session_id":"sf-2","subagent":"investigator"}]}`, nil, mo.None[bool]())
			h.Apply(&status)
			ids := []any{"sf-1", "sf-2"}
			if tc.name == "all inactive" {
				ids = []any{"sf-2"}
			}
			call := testSubagentEvent(2, execution.ToolCall, "subagent_wait", "wait", "", "",
				map[string]any{"session_ids": ids, "mode": "all", "timeout_seconds": float64(30)}, mo.None[bool]())
			h.Apply(&call)

			// Act by observing the wait result and rendering both views.
			result := testSubagentEvent(
				3,
				execution.ToolResult,
				"subagent_wait",
				"wait",
				"",
				tc.payload,
				nil,
				mo.None[bool](),
			)
			h.Apply(&result)
			collapsed := renderTestHistory(t, &h, 120, false)
			expanded := renderTestHistory(t, &h, 120, true)

			// Assert the summary is only in the collapsed header; expanded details include only applicable fields.
			require.Contains(t, collapsed, "subagent_wait · "+tc.summary)
			require.NotContains(t, expanded, "subagent_wait ·")
			require.Contains(t, expanded, "Timeout: 30s")
			require.NotContains(t, expanded, "Mode:")
			require.NotContains(t, expanded, "mcp-only")
			if tc.inactive != "" {
				require.Contains(t, expanded, "Inactive: "+tc.inactive)
			} else {
				require.NotContains(t, expanded, "Inactive:")
			}
			if tc.outcome != "" {
				require.Contains(t, expanded, tc.outcome)
			}
			if tc.answer != "" {
				require.NotContains(t, collapsed, tc.answer)
				require.Contains(t, expanded, tc.answer)
			}
		})
	}
}

// TestSubagentStatusRendering checks single/multi-session summaries, role learning, expanded, and failed cards.
func TestSubagentStatusRendering(t *testing.T) {
	t.Parallel()

	// Arrange a single-session status call and a multi-session status call.
	var h history
	const token = "sfo_status_token"
	singleCall := testSubagentEvent(
		1,
		execution.ToolCall,
		"subagent_status",
		"st-1",
		"",
		"",
		map[string]any{
			"orchestrator_token": token,
			"session_id":         "sf-1",
		},
		mo.None[bool](),
	)
	singleRes := testSubagentEvent(
		2,
		execution.ToolResult,
		"subagent_status",
		"st-1",
		"",
		`{"sessions":[{"session_id":"sf-1","subagent":"extractor","description":"Scan scripts","status":"running"}]}`,
		nil,
		mo.None[bool](),
	)
	multiCall := testSubagentEvent(3, execution.ToolCall, "subagent_status", "st-2", "", "", map[string]any{
		"orchestrator_token": token,
	}, mo.None[bool]())
	multiRes := testSubagentEvent(
		4,
		execution.ToolResult,
		"subagent_status",
		"st-2",
		"",
		`{"sessions":[`+
			`{"session_id":"sf-1","subagent":"extractor","description":"Scan scripts","status":"running"},`+
			`{"session_id":"sf-2","subagent":"analyst","description":"Review docs","status":"idle","outcome":"completed"}]}`,
		nil,
		mo.None[bool](),
	)
	failRes := testSubagentEvent(
		5,
		execution.ToolResult,
		"subagent_status",
		"st-3",
		"",
		`{"error":"expired token"}`,
		map[string]any{"session_id": "sf-1"},
		mo.Some(true),
	)

	// Act by replaying all status events and rendering collapsed and expanded views.
	for _, ev := range []execution.HistoryEvent{singleCall, singleRes, multiCall, multiRes, failRes} {
		h.Apply(&ev)
	}
	collapsed := renderTestHistory(t, &h, 120, false)
	expanded := renderTestHistory(t, &h, 120, true)

	// Assert single-session, multi-session summary, failure, and structured expanded rows without token.
	require.Contains(t, collapsed, "◆  subagent_status · sf-1 (extractor): running")
	require.Contains(t, collapsed, "◆  subagent_status · 2 sessions (1 running, 1 completed)")
	require.Contains(t, collapsed, "◆  subagent_status · sf-1 (extractor) · failed")
	require.Contains(t, collapsed, "expired token")
	require.NotContains(t, collapsed, token)

	require.Contains(t, expanded, "sf-1 (extractor): running · Scan scripts")
	require.Contains(t, expanded, "sf-2 (analyst): completed · Review docs")
	require.NotContains(t, expanded, `"sessions"`)
	require.NotContains(t, expanded, token)
}

// TestSubagentCanonicalServerRendering verifies only the canonical server receives a Subagent card.
func TestSubagentCanonicalServerRendering(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		server, tool, heading string
	}{
		{server: "subfleet", tool: "subagent_start", heading: "◆  subagent_start · extractor"},
		{server: "catalog", tool: "subagent_start", heading: "○  catalog/subagent_start"},
		{server: "", tool: "subagent_start", heading: "○  subagent_start"},
		{server: "", tool: "mcp_subfleet_subagent_start", heading: "○  mcp_subfleet_subagent_start"},
	} {
		// Arrange a native tool call whose name alone is not authoritative.
		var h history
		call := testSubagentEvent(1, execution.ToolCall, tc.tool, "c-1", "", "",
			map[string]any{"subagent": "extractor"}, mo.None[bool]())
		call.Facts.ToolServer = mo.EmptyableToOption(tc.server)
		// Act by rendering the pending call.
		h.Apply(&call)
		frame := renderTestHistory(t, &h, 100, false)
		// Assert the canonical identity determines the displayed row.
		require.Contains(t, frame, tc.heading)
	}
}

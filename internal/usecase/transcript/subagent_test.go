//go:build !integration

package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
)

func makeToolEvent(
	seq, prompt int64,
	outKind execution.OutputKind,
	tool, toolID, subject, text string,
	args map[string]any,
	failed mo.Option[bool],
) execution.HistoryEvent {
	f := emptyFacts()
	f.OutputKind = mo.Some(outKind)
	f.ToolName = mo.Some(tool)
	f.ToolCallID = mo.Some(toolID)
	f.ToolSubject = mo.Some(subject)
	f.Text = mo.Some(text)
	f.ToolArgs = args
	f.Failed = failed
	return makeEvent(seq, prompt, execution.Output, time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), f)
}

// TestSubagentInitLeavesRawResultEmptyAndParsesLists checks init populates lists while keeping RawResult empty.
func TestSubagentInitLeavesRawResultEmptyAndParsesLists(t *testing.T) {
	t.Parallel()

	// Arrange an init call and a rich result containing orchestrator_token, subagents, and workflows.
	var p Projector
	call := makeToolEvent(1, 1, execution.ToolCall, "mcp_subfleet_init", "c-init", "", "", nil, mo.None[bool]())
	resEv := makeToolEvent(
		2, 1, execution.ToolResult, "mcp_subfleet_init", "c-init", "",
		`{"orchestrator_token":"sfo_opaque_secret",`+
			`"subagents":[{"name":"coder","description":"Writes code"}],`+
			`"workflows":[{"id":"coding","description":"Coding flow"}]}`,
		nil, mo.Some(false),
	)

	// Act by applying the call and its result.
	cRes := p.Apply(call)
	require.Len(t, cRes.Patches, 1)
	require.Equal(t, PatchAppend, cRes.Patches[0].Op)
	require.Equal(t, Subagent, cRes.Patches[0].Entry.Kind)

	rRes := p.Apply(resEv)

	// Assert RawResult stays empty on SubagentOpInit while structured lists are populated.
	require.Len(t, rRes.Patches, 1)
	require.Equal(t, PatchUpdate, rRes.Patches[0].Op)
	sub, ok := rRes.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpInit, sub.Op)
	require.Equal(t, SubagentSucceeded, sub.State)
	require.Empty(t, sub.RawResult)
	require.Equal(t, []SubagentListItem{{Name: "coder", Description: "Writes code"}}, sub.InitSubagents)
	require.Equal(t, []SubagentWorkflowItem{{ID: "coding", Description: "Coding flow"}}, sub.AvailableWorkflows)
	require.Equal(t, StatusSuccess, rRes.Patches[0].Entry.Status)

	// Arrange and Act on a failed init call.
	failCall := makeToolEvent(3, 1, execution.ToolCall, "init", "c-init-fail", "", "", nil, mo.None[bool]())
	failRes := makeToolEvent(
		4, 1, execution.ToolResult, "init", "c-init-fail", "",
		`{"error":"delegation disabled"}`,
		nil, mo.Some(true),
	)
	p.Apply(failCall)
	out := p.Apply(failRes)

	// Assert failed init keeps RawResult empty and preserves unwrapped ErrorText.
	failedSub, ok := out.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentFailed, failedSub.State)
	require.Empty(t, failedSub.RawResult)
	require.Equal(t, "delegation disabled", failedSub.ErrorText)
	require.Equal(t, StatusFailure, out.Patches[0].Entry.Status)
}

// TestSubagentAll24FieldsAndRoleLearning verifies every SubagentCall field, role learning, and revision bumps.
func TestSubagentAll24FieldsAndRoleLearning(t *testing.T) {
	t.Parallel()

	// Arrange a zero-value projector.
	var p Projector

	// Act 1: subagent_list.
	p.Apply(
		makeToolEvent(1, 1, execution.ToolCall, "mcp_subfleet_subagent_list", "c-list", "", "", nil, mo.None[bool]()),
	)
	listOut := p.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "mcp_subfleet_subagent_list", "c-list", "",
		`{"subagents":[{"name":"reviewer","description":"Reviews diffs"}]}`,
		nil, mo.Some(false),
	))
	listCall, ok := listOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpList, listCall.Op)
	require.True(t, listCall.ListParsed)
	require.Equal(t, []SubagentListItem{{Name: "reviewer", Description: "Reviews diffs"}}, listCall.ListItems)
	require.NotEmpty(t, listCall.RawResult)
	require.False(t, listOut.RolesChanged)

	// Act 2: subagent_start with nested Arguments envelope teaches session_id -> role and bumps revisions.
	startArgs := map[string]any{
		"ServerName": "subfleet",
		"ToolName":   "subagent_start",
		"Arguments": map[string]any{
			"orchestrator_token": "sfo_hidden",
			"subagent":           "coder",
			"cwd":                "/repo/work",
			"description":        "Implement step 1",
			"prompt":             "Build projector\r\nnow",
		},
	}
	p.Apply(
		makeToolEvent(
			3,
			1,
			execution.ToolCall,
			"execute",
			"c-start",
			"MCP Tool subagent_start",
			"",
			startArgs,
			mo.None[bool](),
		),
	)
	revBeforeRole := p.Revision()
	reflowBeforeRole := p.ReflowRevision()
	startOut := p.Apply(makeToolEvent(
		4, 1, execution.ToolResult, "execute", "c-start", "",
		`{"session_id":"sf-child-1"}`,
		nil, mo.Some(false),
	))

	// Assert start fields, learned role, RolesChanged, and Revision/ReflowRevision bumps.
	require.True(t, startOut.RolesChanged)
	require.Greater(t, p.Revision(), revBeforeRole+1)
	require.Greater(t, p.ReflowRevision(), reflowBeforeRole+1)
	require.Equal(t, map[string]string{"sf-child-1": "coder"}, p.SubagentRoles())

	startCall, ok := startOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpStart, startCall.Op)
	require.Equal(t, "coder", startCall.TargetRole)
	require.Equal(t, "/repo/work", startCall.CWD)
	require.Equal(t, "Implement step 1", startCall.Description)
	require.Equal(t, "Build projector\nnow", startCall.Prompt)
	require.Equal(t, "sf-child-1", startCall.StartedID)

	// Act 3: subagent_send.
	sendOut := p.Apply(makeToolEvent(
		5, 1, execution.ToolCall, "subagent_send", "c-send", "", "",
		map[string]any{"session_id": "sf-child-1", "message": "Continue\r\nplease"},
		mo.None[bool](),
	))
	sendCall, ok := sendOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpSend, sendCall.Op)
	require.Equal(t, "sf-child-1", sendCall.TargetSessionID)
	require.Equal(t, "Continue\nplease", sendCall.Message)

	// Act 4: subagent_wait with timeout and response (including explicit empty response).
	p.Apply(makeToolEvent(
		6, 1, execution.ToolCall, "subagent_wait", "c-wait", "", "",
		map[string]any{
			"session_ids":     []any{"sf-child-1", "sf-child-2"},
			"mode":            "any",
			"timeout_seconds": float64(45),
		},
		mo.None[bool](),
	))
	waitOut := p.Apply(makeToolEvent(
		7, 1, execution.ToolResult, "subagent_wait", "c-wait", "",
		`{"timed_out":true,"results":[{"session_id":"sf-child-1","outcome":"completed","response":""}]}`,
		nil, mo.Some(false),
	))
	waitCall, ok := waitOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpWait, waitCall.Op)
	require.Equal(t, []string{"sf-child-1", "sf-child-2"}, waitCall.SessionIDs)
	require.Equal(t, "any", waitCall.Mode)
	require.Equal(t, mo.Some(float64(45)), waitCall.TimeoutSeconds)
	require.True(t, waitCall.WaitParsed)
	require.True(t, waitCall.WaitTimeout)
	require.Equal(t, StatusWarning, waitOut.Patches[0].Entry.Status)
	require.Equal(t, []SubagentWaitResult{{
		ID:       "sf-child-1",
		Outcome:  "completed",
		Response: mo.Some(""),
	}}, waitCall.WaitResults)

	// Act 5: subagent_status teaches a second role and bumps revisions.
	p.Apply(makeToolEvent(8, 1, execution.ToolCall, "subagent_status", "c-status", "", "", nil, mo.None[bool]()))
	statusOut := p.Apply(makeToolEvent(
		9,
		1,
		execution.ToolResult,
		"subagent_status",
		"c-status",
		"",
		`{"sessions":[{"session_id":"sf-child-2","subagent":"reviewer",`+
			`"description":"Review","status":"idle","outcome":"completed"}]}`,
		nil,
		mo.Some(false),
	))
	require.True(t, statusOut.RolesChanged)
	require.Equal(t, map[string]string{
		"sf-child-1": "coder",
		"sf-child-2": "reviewer",
	}, p.SubagentRoles())
	statusCall, ok := statusOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, statusCall.StatusParsed)
	require.Equal(t, []SubagentStatusSession{{
		ID:          "sf-child-2",
		Subagent:    "reviewer",
		Description: "Review",
		Status:      "idle",
		Outcome:     "completed",
	}}, statusCall.Sessions)

	// Act 6: subagent_stop.
	p.Apply(makeToolEvent(
		10, 1, execution.ToolCall, "subagent_stop", "c-stop", "", "",
		map[string]any{"session_id": "sf-child-1"},
		mo.None[bool](),
	))
	stopOut := p.Apply(makeToolEvent(
		11, 1, execution.ToolResult, "subagent_stop", "c-stop", "",
		`{"outcome":"stopped"}`,
		nil, mo.Some(false),
	))
	stopCall, ok := stopOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpStop, stopCall.Op)
	require.Equal(t, "sf-child-1", stopCall.TargetSessionID)
	require.Equal(t, "stopped", stopCall.StopOutcome)
}

// TestSubagentOrphanResultAndInitServerFilter verifies orphan role learning and ServerName init filtering.
func TestSubagentOrphanResultAndInitServerFilter(t *testing.T) {
	t.Parallel()

	// Arrange a projector with an orphan subagent_start result and non-subfleet init tool call.
	var p Projector

	// Act 1: apply an orphan subagent_start result carrying role in args and session_id in result.
	orphanOut := p.Apply(makeToolEvent(
		1, 1, execution.ToolResult, "subagent_start", "orphan-start", "",
		`{"session_id":"sf-orphan"}`,
		map[string]any{"agent": "analyst"},
		mo.Some(false),
	))

	// Assert orphan subagent result emits one PatchAppend and learns the role.
	require.True(t, orphanOut.RolesChanged)
	require.Len(t, orphanOut.Patches, 1)
	require.Equal(t, PatchAppend, orphanOut.Patches[0].Op)
	require.Equal(t, Subagent, orphanOut.Patches[0].Entry.Kind)
	require.Equal(t, map[string]string{"sf-orphan": "analyst"}, p.SubagentRoles())

	// Act 2: apply an execute call targeting another MCP server's init tool vs subfleet's init tool.
	otherOut := p.Apply(makeToolEvent(
		2, 1, execution.ToolCall, "execute", "c-other", "", "",
		map[string]any{"ServerName": "other", "ToolName": "init"},
		mo.None[bool](),
	))
	subfleetOut := p.Apply(makeToolEvent(
		3, 1, execution.ToolCall, "execute", "c-sf", "", "",
		map[string]any{"ServerName": "subfleet", "ToolName": "init"},
		mo.None[bool](),
	))

	// Assert only subfleet's init matches Subagent entry; other server's init stays generic Tool.
	require.Equal(t, Tool, otherOut.Patches[0].Entry.Kind)
	require.Equal(t, Subagent, subfleetOut.Patches[0].Entry.Kind)
}

// TestSubagentDoubleUnderscoreInitRecognizedAndOmitsToken verifies mcp__subfleet__init is recognized for both
// paired and orphan results, omits orchestrator_token, and still rejects unrelated *_init tool names.
func TestSubagentDoubleUnderscoreInitRecognizedAndOmitsToken(t *testing.T) {
	t.Parallel()

	// Arrange a projector and a double-underscore mcp__subfleet__init call + result with orchestrator_token.
	var p Projector
	initPayload := `{"orchestrator_token":"sfo_secret_double_underscore",` +
		`"subagents":[{"name":"coder","description":"Writes code"}],` +
		`"workflows":[{"id":"coding","description":"Coding flow"}]}`

	// Act 1: apply paired mcp__subfleet__init call and result.
	callOut := p.Apply(makeToolEvent(
		1, 1, execution.ToolCall, "mcp__subfleet__init", "c-init-du", "", "", nil, mo.None[bool](),
	))
	resOut := p.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "mcp__subfleet__init", "c-init-du", "", initPayload, nil, mo.Some(false),
	))

	// Assert paired mcp__subfleet__init is projected as SubagentOpInit with structured lists and no token leak.
	require.Len(t, callOut.Patches, 1)
	require.Equal(t, Subagent, callOut.Patches[0].Entry.Kind)
	require.Len(t, resOut.Patches, 1)
	require.Equal(t, PatchUpdate, resOut.Patches[0].Op)
	pairedEntry := resOut.Patches[0].Entry
	pairedSub, ok := pairedEntry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpInit, pairedSub.Op)
	require.Equal(t, SubagentSucceeded, pairedSub.State)
	require.Empty(t, pairedSub.RawResult)
	require.Equal(t, []SubagentListItem{{Name: "coder", Description: "Writes code"}}, pairedSub.InitSubagents)
	require.Equal(t, []SubagentWorkflowItem{{ID: "coding", Description: "Coding flow"}}, pairedSub.AvailableWorkflows)
	require.Empty(t, pairedEntry.Result)
	require.Empty(t, pairedEntry.Detail)
	encodedPaired, err := json.Marshal(pairedEntry)
	require.NoError(t, err)
	require.NotContains(t, string(encodedPaired), "orchestrator_token")
	require.NotContains(t, string(encodedPaired), "sfo_secret_double_underscore")

	// Act 2: apply an orphan mcp__subfleet__init result.
	orphanOut := p.Apply(makeToolEvent(
		3, 1, execution.ToolResult, "mcp__subfleet__init", "c-init-du-orphan", "", initPayload, nil, mo.Some(false),
	))

	// Assert orphan mcp__subfleet__init is appended as SubagentOpInit without leaking orchestrator_token.
	require.Len(t, orphanOut.Patches, 1)
	require.Equal(t, PatchAppend, orphanOut.Patches[0].Op)
	orphanEntry := orphanOut.Patches[0].Entry
	require.Equal(t, Subagent, orphanEntry.Kind)
	orphanSub, ok := orphanEntry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpInit, orphanSub.Op)
	require.Equal(t, SubagentSucceeded, orphanSub.State)
	require.Empty(t, orphanSub.RawResult)
	require.Equal(t, []SubagentListItem{{Name: "coder", Description: "Writes code"}}, orphanSub.InitSubagents)
	require.Equal(t, []SubagentWorkflowItem{{ID: "coding", Description: "Coding flow"}}, orphanSub.AvailableWorkflows)
	encodedOrphan, err := json.Marshal(orphanEntry)
	require.NoError(t, err)
	require.NotContains(t, string(encodedOrphan), "orchestrator_token")
	require.NotContains(t, string(encodedOrphan), "sfo_secret_double_underscore")

	// Act 3: apply unrelated *_init tool calls.
	otherDouble := p.Apply(makeToolEvent(
		4, 1, execution.ToolCall, "mcp__other__init", "c-other-du", "", "", nil, mo.None[bool](),
	))
	otherSingle := p.Apply(makeToolEvent(
		5, 1, execution.ToolCall, "custom_init", "c-other-single", "", "", nil, mo.None[bool](),
	))

	// Assert unrelated *_init tools stay generic Tool entries.
	require.Equal(t, Tool, otherDouble.Patches[0].Entry.Kind)
	require.Equal(t, Tool, otherSingle.Patches[0].Entry.Kind)
}

// TestSubagentNativeMCPEnvelopesAndRoleLearning verifies Codex structuredContent and Pi details/content envelopes
// populate structured fields, learn subagent roles, avoid false-empty Parsed flags, and handle envelope errors.
func TestSubagentNativeMCPEnvelopesAndRoleLearning(t *testing.T) {
	t.Parallel()

	// Arrange a projector for Codex structuredContent envelopes.
	var codexProj Projector

	// Act 1: Codex structuredContent for init, list, start, status, wait, and stop.
	codexProj.Apply(makeToolEvent(
		1, 1, execution.ToolCall, "mcp__subfleet__init", "cx-init", "", "", nil, mo.None[bool](),
	))
	cxInitOut := codexProj.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "mcp__subfleet__init", "cx-init", "",
		`{"content":[{"type":"text","text":"initialized"}],`+
			`"structuredContent":{"orchestrator_token":"sfo_cx_secret",`+
			`"subagents":[{"name":"coder","description":"Codes"}],`+
			`"workflows":[{"id":"fix","description":"Fixes bugs"}]},"isError":false}`,
		nil, mo.Some(false),
	))

	codexProj.Apply(makeToolEvent(
		3, 1, execution.ToolCall, "mcp__subfleet__subagent_list", "cx-list", "", "", nil, mo.None[bool](),
	))
	cxListOut := codexProj.Apply(makeToolEvent(
		4, 1, execution.ToolResult, "mcp__subfleet__subagent_list", "cx-list", "",
		`{"content":[{"type":"text","text":"listed"}],`+
			`"structuredContent":{"subagents":[{"name":"reviewer","description":"Reviews"}]}}`,
		nil, mo.Some(false),
	))

	codexProj.Apply(makeToolEvent(
		5, 1, execution.ToolCall, "mcp__subfleet__subagent_start", "cx-start", "", "",
		map[string]any{"subagent": "coder", "description": "Start coder"},
		mo.None[bool](),
	))
	cxStartOut := codexProj.Apply(makeToolEvent(
		6, 1, execution.ToolResult, "mcp__subfleet__subagent_start", "cx-start", "",
		`{"content":[{"type":"text","text":"started"}],`+
			`"structuredContent":{"session_id":"sf-cx-1"}}`,
		nil, mo.Some(false),
	))

	codexProj.Apply(makeToolEvent(
		7, 1, execution.ToolCall, "mcp__subfleet__subagent_status", "cx-status", "", "", nil, mo.None[bool](),
	))
	cxStatusOut := codexProj.Apply(makeToolEvent(
		8, 1, execution.ToolResult, "mcp__subfleet__subagent_status", "cx-status", "",
		`{"content":[{"type":"text","text":"status"}],`+
			`"structuredContent":{"sessions":[{"session_id":"sf-cx-2","subagent":"investigator",`+
			`"description":"Investigate","status":"running","outcome":""}]}}`,
		nil, mo.Some(false),
	))

	codexProj.Apply(makeToolEvent(
		9, 1, execution.ToolCall, "mcp__subfleet__subagent_wait", "cx-wait", "", "", nil, mo.None[bool](),
	))
	cxWaitOut := codexProj.Apply(makeToolEvent(
		10, 1, execution.ToolResult, "mcp__subfleet__subagent_wait", "cx-wait", "",
		`{"content":[{"type":"text","text":"waited"}],`+
			`"structuredContent":{"timed_out":true,`+
			`"results":[{"session_id":"sf-cx-1","outcome":"completed","response":"done"}]}}`,
		nil, mo.Some(false),
	))

	codexProj.Apply(makeToolEvent(
		11, 1, execution.ToolCall, "mcp__subfleet__subagent_stop", "cx-stop", "", "", nil, mo.None[bool](),
	))
	cxStopOut := codexProj.Apply(makeToolEvent(
		12, 1, execution.ToolResult, "mcp__subfleet__subagent_stop", "cx-stop", "",
		`{"content":[{"type":"text","text":"stopped"}],`+
			`"structuredContent":{"outcome":"stopped"}}`,
		nil, mo.Some(false),
	))

	// Assert Codex structuredContent unwraps all six ops and learns roles.
	cxInitSub, ok := cxInitOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Empty(t, cxInitSub.RawResult)
	require.Equal(t, []SubagentListItem{{Name: "coder", Description: "Codes"}}, cxInitSub.InitSubagents)
	require.Equal(t, []SubagentWorkflowItem{{ID: "fix", Description: "Fixes bugs"}}, cxInitSub.AvailableWorkflows)

	cxListSub, ok := cxListOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, cxListSub.ListParsed)
	require.Equal(t, []SubagentListItem{{Name: "reviewer", Description: "Reviews"}}, cxListSub.ListItems)

	cxStartSub, ok := cxStartOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, "sf-cx-1", cxStartSub.StartedID)
	require.True(t, cxStartOut.RolesChanged)

	cxStatusSub, ok := cxStatusOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, cxStatusSub.StatusParsed)
	require.True(t, cxStatusOut.RolesChanged)
	require.Equal(t, []SubagentStatusSession{{
		ID:          "sf-cx-2",
		Subagent:    "investigator",
		Description: "Investigate",
		Status:      "running",
		Outcome:     "",
	}}, cxStatusSub.Sessions)
	require.Equal(t, map[string]string{
		"sf-cx-1": "coder",
		"sf-cx-2": "investigator",
	}, codexProj.SubagentRoles())

	cxWaitSub, ok := cxWaitOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, cxWaitSub.WaitParsed)
	require.True(t, cxWaitSub.WaitTimeout)
	require.Equal(t, []SubagentWaitResult{{
		ID:       "sf-cx-1",
		Outcome:  "completed",
		Response: mo.Some("done"),
	}}, cxWaitSub.WaitResults)

	cxStopSub, ok := cxStopOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, "stopped", cxStopSub.StopOutcome)

	// Arrange a projector for Pi details + content text-block envelopes.
	var piProj Projector

	// Act 2: Pi envelopes with content text JSON and non-null details (both metadata details and payload details).
	piProj.Apply(makeToolEvent(
		1, 1, execution.ToolCall, "mcp__subfleet__init", "pi-init", "", "", nil, mo.None[bool](),
	))
	piInitOut := piProj.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "mcp__subfleet__init", "pi-init", "",
		`{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_pi_secret\",`+
			`\"subagents\":[{\"name\":\"extractor\",\"description\":\"Extracts\"}],`+
			`\"workflows\":[{\"id\":\"check\",\"description\":\"Checks\"}]}"}],"details":{"durationMs":15}}`,
		nil, mo.Some(false),
	))

	piProj.Apply(makeToolEvent(
		3, 1, execution.ToolCall, "mcp__subfleet__subagent_list", "pi-list", "", "", nil, mo.None[bool](),
	))
	piListOut := piProj.Apply(makeToolEvent(
		4, 1, execution.ToolResult, "mcp__subfleet__subagent_list", "pi-list", "",
		`{"content":[{"type":"text","text":"{\"subagents\":[{\"name\":\"coder\",\"description\":\"Codes\"}]}"}],`+
			`"details":{"source":"mcp"}}`,
		nil, mo.Some(false),
	))

	piProj.Apply(makeToolEvent(
		5, 1, execution.ToolCall, "mcp__subfleet__subagent_start", "pi-start", "", "",
		map[string]any{"subagent": "extractor"},
		mo.None[bool](),
	))
	piStartOut := piProj.Apply(makeToolEvent(
		6, 1, execution.ToolResult, "mcp__subfleet__subagent_start", "pi-start", "",
		`{"content":[{"type":"text","text":"{\"session_id\":\"sf-pi-1\"}"}],"details":{"durationMs":8}}`,
		nil, mo.Some(false),
	))

	piProj.Apply(makeToolEvent(
		7, 1, execution.ToolCall, "mcp__subfleet__subagent_status", "pi-status", "", "", nil, mo.None[bool](),
	))
	piStatusOut := piProj.Apply(makeToolEvent(
		8, 1, execution.ToolResult, "mcp__subfleet__subagent_status", "pi-status", "",
		`{"content":[{"type":"text","text":"ok"}],`+
			`"details":{"sessions":[{"session_id":"sf-pi-2","subagent":"reviewer",`+
			`"description":"Review","status":"idle","outcome":"completed"}]}}`,
		nil, mo.Some(false),
	))

	piProj.Apply(makeToolEvent(
		9, 1, execution.ToolCall, "mcp__subfleet__subagent_wait", "pi-wait", "", "", nil, mo.None[bool](),
	))
	piWaitOut := piProj.Apply(makeToolEvent(
		10, 1, execution.ToolResult, "mcp__subfleet__subagent_wait", "pi-wait", "",
		`{"content":[{"type":"text","text":"{\"timed_out\":false,`+
			`\"results\":[{\"session_id\":\"sf-pi-1\",\"outcome\":\"completed\",\"response\":\"ok\"}]}"}],`+
			`"details":{"durationMs":20}}`,
		nil, mo.Some(false),
	))

	piProj.Apply(makeToolEvent(
		11, 1, execution.ToolCall, "mcp__subfleet__subagent_stop", "pi-stop", "", "", nil, mo.None[bool](),
	))
	piStopOut := piProj.Apply(makeToolEvent(
		12, 1, execution.ToolResult, "mcp__subfleet__subagent_stop", "pi-stop", "",
		`{"content":[{"type":"text","text":"{\"outcome\":\"already_stopped\"}"}],"details":{"durationMs":3}}`,
		nil, mo.Some(false),
	))

	// Assert Pi envelopes unwrap all six ops and learn roles from start and status.
	piInitSub, ok := piInitOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Empty(t, piInitSub.RawResult)
	require.Equal(t, []SubagentListItem{{Name: "extractor", Description: "Extracts"}}, piInitSub.InitSubagents)
	require.Equal(t, []SubagentWorkflowItem{{ID: "check", Description: "Checks"}}, piInitSub.AvailableWorkflows)

	piListSub, ok := piListOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, piListSub.ListParsed)
	require.Equal(t, []SubagentListItem{{Name: "coder", Description: "Codes"}}, piListSub.ListItems)

	piStartSub, ok := piStartOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, "sf-pi-1", piStartSub.StartedID)
	require.True(t, piStartOut.RolesChanged)

	piStatusSub, ok := piStatusOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, piStatusSub.StatusParsed)
	require.True(t, piStatusOut.RolesChanged)
	require.Equal(t, map[string]string{
		"sf-pi-1": "extractor",
		"sf-pi-2": "reviewer",
	}, piProj.SubagentRoles())

	piWaitSub, ok := piWaitOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, piWaitSub.WaitParsed)
	require.False(t, piWaitSub.WaitTimeout)
	require.Equal(t, []SubagentWaitResult{{
		ID:       "sf-pi-1",
		Outcome:  "completed",
		Response: mo.Some("ok"),
	}}, piWaitSub.WaitResults)

	piStopSub, ok := piStopOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, "already_stopped", piStopSub.StopOutcome)

	// Act 3: envelopes missing expected keys keep Parsed flags false; isError envelopes mark call failed.
	var edgeProj Projector
	edgeProj.Apply(makeToolEvent(1, 1, execution.ToolCall, "subagent_list", "e-list", "", "", nil, mo.None[bool]()))
	unparsedList := edgeProj.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "subagent_list", "e-list", "",
		`{"content":[{"type":"text","text":"plain text without json"}]}`,
		nil, mo.Some(false),
	))
	edgeProj.Apply(makeToolEvent(3, 1, execution.ToolCall, "subagent_wait", "e-wait", "", "", nil, mo.None[bool]()))
	unparsedWait := edgeProj.Apply(makeToolEvent(
		4, 1, execution.ToolResult, "subagent_wait", "e-wait", "",
		`{"content":[{"type":"text","text":"{\"unexpected\":true}"}]}`,
		nil, mo.Some(false),
	))
	edgeProj.Apply(makeToolEvent(5, 1, execution.ToolCall, "subagent_status", "e-status", "", "", nil, mo.None[bool]()))
	unparsedStatus := edgeProj.Apply(makeToolEvent(
		6, 1, execution.ToolResult, "subagent_status", "e-status", "",
		`{"details":{"unrelated":1}}`,
		nil, mo.Some(false),
	))
	edgeProj.Apply(makeToolEvent(7, 1, execution.ToolCall, "subagent_stop", "e-err", "", "", nil, mo.None[bool]()))
	envErrOut := edgeProj.Apply(makeToolEvent(
		8, 1, execution.ToolResult, "subagent_stop", "e-err", "",
		`{"content":[{"type":"text","text":"{\"error\":\"session not found\"}"}],"isError":true}`,
		nil, mo.Some(false),
	))

	// Assert Parsed flags remain false when expected keys are missing, and isError envelope fails cleanly.
	unparsedListSub, ok := unparsedList.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.False(t, unparsedListSub.ListParsed)

	unparsedWaitSub, ok := unparsedWait.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.False(t, unparsedWaitSub.WaitParsed)

	unparsedStatusSub, ok := unparsedStatus.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.False(t, unparsedStatusSub.StatusParsed)

	envErrSub, ok := envErrOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentFailed, envErrSub.State)
	require.Equal(t, "session not found", envErrSub.ErrorText)
	require.Equal(t, StatusFailure, envErrOut.Patches[0].Entry.Status)
}

// TestSubagentWaitTimeoutSecondsPreservedNumber verifies floatArg parses jsontext.Value numbers decoded
// with jsonopts.PreserveNumbers() and returns None for invalid numeric strings.
func TestSubagentWaitTimeoutSecondsPreservedNumber(t *testing.T) {
	t.Parallel()

	// Arrange ToolArgs unmarshaled with jsonopts.PreserveNumbers(), matching SQLite and Operator SSE decoding.
	var args map[string]any
	err := json.Unmarshal(
		[]byte(`{"session_ids":["sf-1"],"mode":"all","timeout_seconds":45}`),
		&args,
		jsonopts.PreserveNumbers(),
	)
	require.NoError(t, err)

	// Act by projecting a subagent_wait call with preserved numeric timeout_seconds.
	var p Projector
	out := p.Apply(makeToolEvent(
		1, 1, execution.ToolCall, "subagent_wait", "c-wait-num", "", "", args, mo.None[bool](),
	))

	// Assert TimeoutSeconds is populated as mo.Some(45.0).
	require.Len(t, out.Patches, 1)
	sub, ok := out.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, mo.Some(45.0), sub.TimeoutSeconds)

	// Arrange and Act with an invalid numeric jsontext.Value.
	invalidOut := p.Apply(makeToolEvent(
		2, 1, execution.ToolCall, "subagent_wait", "c-wait-bad", "", "",
		map[string]any{"timeout_seconds": jsontext.Value("not-a-number")},
		mo.None[bool](),
	))

	// Assert invalid jsontext.Value gracefully produces mo.None[float64]().
	invalidSub, ok := invalidOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.True(t, invalidSub.TimeoutSeconds.IsAbsent())
}

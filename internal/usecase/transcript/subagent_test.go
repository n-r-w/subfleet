//go:build !integration

package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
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
	if tool == "init" || strings.HasPrefix(tool, "subagent_") {
		f.ToolServer = mo.Some("subfleet")
	}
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
	call := makeToolEvent(1, 1, execution.ToolCall, "init", "c-init", "", "", nil, mo.None[bool]())
	resEv := makeToolEvent(
		2, 1, execution.ToolResult, "init", "c-init", "",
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

// TestSubagentSendAcknowledgement distinguishes an empty acknowledgement from an unparsed response.
func TestSubagentSendAcknowledgement(t *testing.T) {
	t.Parallel()

	// Arrange standalone terminal sends as seen when the invocation is outside the page.
	var p Projector
	ack := makeToolEvent(1, 1, execution.ToolResult, "subagent_send", "ack", "", "{}", nil, mo.Some(false))
	unparsed := makeToolEvent(2, 1, execution.ToolResult, "subagent_send", "raw", "", "unexpected", nil, mo.Some(false))

	// Act by projecting both results.
	ackEntry := p.Apply(ack).Patches[0].Entry
	rawEntry := p.Apply(unparsed).Patches[0].Entry

	// Assert the acknowledgement is structured and only the unparsed response has a fallback.
	require.Equal(t, SubagentSucceeded, ackEntry.Subagent.MustGet().State)
	require.Empty(t, ackEntry.Subagent.MustGet().RawResult)
	require.Equal(t, "unexpected", rawEntry.Subagent.MustGet().RawResult)
}

// TestSubagentAll24FieldsAndRoleLearning verifies every SubagentCall field, role learning, and revision bumps.
func TestSubagentAll24FieldsAndRoleLearning(t *testing.T) {
	t.Parallel()

	// Arrange a zero-value projector.
	var p Projector

	// Act 1: subagent_list.
	p.Apply(
		makeToolEvent(1, 1, execution.ToolCall, "subagent_list", "c-list", "", "", nil, mo.None[bool]()),
	)
	listOut := p.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "subagent_list", "c-list", "",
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

	// Act 2: canonical subagent_start teaches session_id -> role and bumps revisions.
	startArgs := map[string]any{
		"orchestrator_token": "sfo_hidden",
		"subagent":           "coder",
		"cwd":                "/repo/work",
		"description":        "Implement step 1",
		"prompt":             "Build projector\r\nnow",
	}
	p.Apply(
		makeToolEvent(
			3,
			1,
			execution.ToolCall,
			"subagent_start",
			"c-start",
			"",
			"",
			startArgs,
			mo.None[bool](),
		),
	)
	revBeforeRole := p.Revision()
	reflowBeforeRole := p.ReflowRevision()
	startOut := p.Apply(makeToolEvent(
		4, 1, execution.ToolResult, "subagent_start", "c-start", "",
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

	// Act 4: subagent_wait with historical mode, an empty answer, stop attribution, and an inactive session.
	p.Apply(makeToolEvent(
		6, 1, execution.ToolCall, "subagent_wait", "c-wait", "", "",
		map[string]any{
			"session_ids":     []any{"sf-child-1", "sf-child-2", "sf-child-3"},
			"mode":            "any",
			"timeout_seconds": float64(45),
		},
		mo.None[bool](),
	))
	waitOut := p.Apply(makeToolEvent(
		7, 1, execution.ToolResult, "subagent_wait", "c-wait", "",
		`{"results":[{"session_id":"sf-child-1","outcome":"completed","response":""},`+
			`{"session_id":"sf-child-2","outcome":"stopped","stopped_by":"user"}],`+
			`"inactive_session_ids":["sf-child-3"],"notice":"mcp-only"}`,
		nil, mo.Some(false),
	))
	waitCall, ok := waitOut.Patches[0].Entry.Subagent.Get()
	require.True(t, ok)
	require.Equal(t, SubagentOpWait, waitCall.Op)
	require.Equal(t, []string{"sf-child-1", "sf-child-2", "sf-child-3"}, waitCall.SessionIDs)
	require.Equal(t, []string{"sf-child-3"}, waitCall.WaitInactiveSessionIDs)
	require.NotContains(t, waitCall.RawResult, "mcp-only")
	require.Empty(t, waitOut.Patches[0].Entry.ToolArgs)
	require.Equal(t, mo.Some(float64(45)), waitCall.TimeoutSeconds)
	require.True(t, waitCall.WaitParsed)
	require.False(t, waitCall.WaitTimeout)
	require.Equal(t, []SubagentWaitResult{
		{ID: "sf-child-1", Outcome: "completed", StoppedBy: mo.None[string](), Response: mo.Some("")},
		{ID: "sf-child-2", Outcome: "stopped", StoppedBy: mo.Some("user"), Response: mo.None[string]()},
	}, waitCall.WaitResults)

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

	// Act 2: project the same canonical init name from two different servers.
	other := makeToolEvent(2, 1, execution.ToolCall, "init", "c-other", "", "", nil, mo.None[bool]())
	other.Facts.ToolServer = mo.Some("other")
	otherOut := p.Apply(other)
	subfleetOut := p.Apply(makeToolEvent(3, 1, execution.ToolCall, "init", "c-sf", "", "", nil, mo.None[bool]()))

	// Assert only subfleet's init matches Subagent entry; other server's init stays generic Tool.
	require.Equal(t, Tool, otherOut.Patches[0].Entry.Kind)
	require.Equal(t, Subagent, subfleetOut.Patches[0].Entry.Kind)
}

// TestSubagentCanonicalInitOmitsToken verifies both paired and orphan init results hide the token.
func TestSubagentCanonicalInitOmitsToken(t *testing.T) {
	t.Parallel()

	// Arrange a projector and a canonical init call + result with orchestrator_token.
	var p Projector
	initPayload := `{"orchestrator_token":"sfo_secret_double_underscore",` +
		`"subagents":[{"name":"coder","description":"Writes code"}],` +
		`"workflows":[{"id":"coding","description":"Coding flow"}]}`

	// Act 1: apply paired init call and result.
	callOut := p.Apply(makeToolEvent(
		1, 1, execution.ToolCall, "init", "c-init-du", "", "", nil, mo.None[bool](),
	))
	resOut := p.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "init", "c-init-du", "", initPayload, nil, mo.Some(false),
	))

	// Assert paired init is projected as SubagentOpInit with structured lists and no token leak.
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

	// Act 2: apply an orphan init result.
	orphanOut := p.Apply(makeToolEvent(
		3, 1, execution.ToolResult, "init", "c-init-du-orphan", "", initPayload, nil, mo.Some(false),
	))

	// Assert orphan init is appended as SubagentOpInit without leaking orchestrator_token.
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

// TestSubagentNormalizedPayloadUsesDriverFacts separates normalized payload from raw envelopes.
func TestSubagentNormalizedPayloadUsesDriverFacts(t *testing.T) {
	t.Parallel()
	// Arrange a canonical status observation and normalized result, with an unrelated raw envelope.
	var p Projector
	start := makeToolEvent(1, 1, execution.ToolCall, "subagent_status", "status", "", "", nil, mo.None[bool]())
	result := makeToolEvent(2, 1, execution.ToolResult, "subagent_status", "status", "",
		`{"details":{"sessions":[{"session_id":"ignored","subagent":"raw"}]},"isError":true}`, nil, mo.Some(false))
	result.Facts.ToolOutput = mo.Some(`{"sessions":[{"session_id":"sf-1","subagent":"reviewer"}]}`)
	// Act by projecting the raw and normalized fields together.
	p.Apply(start)
	out := p.Apply(result)
	// Assert the normalized payload and driver finality are authoritative.
	call := out.Patches[0].Entry.Subagent.MustGet()
	require.True(t, call.StatusParsed)
	require.Equal(t, SubagentSucceeded, call.State)
	require.Equal(t, map[string]string{"sf-1": "reviewer"}, p.SubagentRoles())

	// Act on a canonical list with an envelope but no normalized payload.
	list := p.Apply(makeToolEvent(3, 1, execution.ToolResult, "subagent_list", "list", "",
		`{"structuredContent":{"subagents":[]}}`, nil, mo.Some(false)))
	// Assert the projector does not parse a client envelope.
	require.False(t, list.Patches[0].Entry.Subagent.MustGet().ListParsed)
}

// TestUnmatchedMonitorWaitDropsMCPNotice checks display when a native wait lacks a verified counterpart.
func TestUnmatchedMonitorWaitDropsMCPNotice(t *testing.T) {
	t.Parallel()
	// Arrange the Monitor projector and a recorded wait with legacy arguments.
	var p Projector
	p.SetVerifiedActions(nil)
	p.Apply(makeToolEvent(1, 1, execution.ToolCall, "subagent_wait", "wait", "", "",
		map[string]any{"mode": "all", "session_ids": []string{"sf-1"}}, mo.None[bool]()))

	// Act by projecting the native result before a corresponding journal action is available.
	result := p.Apply(makeToolEvent(2, 1, execution.ToolResult, "subagent_wait", "wait", "",
		`{"results":[],"inactive_session_ids":["sf-1"],"notice":"mcp-only"}`, nil, mo.Some(false)))

	// Assert the unmatched row retains the structured facts but exposes neither legacy mode nor MCP copy.
	require.Len(t, result.Patches, 1)
	entry := result.Patches[0].Entry
	require.False(t, entry.Hidden)
	require.JSONEq(t, `{"results":[],"inactive_session_ids":["sf-1"]}`, entry.Result)
	for _, arg := range entry.ToolArgs {
		require.NotEqual(t, "mode", arg.Key)
	}
}

// TestVerifiedStopMatchesOnlyItsTarget keeps a second native stop visible even when both children share a role.
func TestVerifiedStopMatchesOnlyItsTarget(t *testing.T) {
	t.Parallel()
	// Arrange a verified invocation and two native stop observations using caller-local identities.
	var p Projector
	p.SetVerifiedActions([]delegation.Action{{
		ID:              "",
		Owner:           "",
		Tool:            delegation.Stop,
		CallerSessionID: mo.None[string](),
		CallerAttempt:   mo.None[int64](),
		CallerPrompt:    mo.Some(int64(1)),
		Invoked:         0,
		InvokedAt:       time.Time{},
		Effect:          mo.None[int64](),
		Returned:        mo.None[int64](),
		ReturnedAt:      mo.None[time.Time](),
		TargetID:        mo.None[string](),
		TargetLocalID:   mo.Some("second"),
		TargetAttempt:   mo.None[int64](),
		TargetPrompt:    mo.None[int64](),
		TargetSeq:       mo.None[int64](),
		TargetCursor:    mo.None[int64](),
		Targets:         nil,
		Timeout:         0,
		TimedOut:        mo.None[bool](),
		Canceled:        false,
		Diagnostic:      mo.None[string](),
	}})

	// Act by observing a successful unmatched stop and then the corroborated echo.
	first := p.Apply(
		makeToolEvent(1, 1, execution.ToolResult, delegation.Stop, "first-call", "", `{"outcome":"stopped"}`,
			map[string]any{"session_id": "first", "subagent": "worker"}, mo.Some(false)),
	)
	second := p.Apply(
		makeToolEvent(2, 1, execution.ToolResult, delegation.Stop, "second-call", "", `{"outcome":"stopped"}`,
			map[string]any{"local_id": "second", "subagent": "worker"}, mo.Some(false)),
	)

	// Assert the unmatched native observation keeps its structured Stop details.
	require.False(t, first.Patches[0].Entry.Hidden)
	require.Equal(t, SubagentOpStop, first.Patches[0].Entry.Subagent.MustGet().Op)
	require.Equal(t, "first", first.Patches[0].Entry.Subagent.MustGet().TargetSessionID)
	require.True(t, second.Patches[0].Entry.Hidden)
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

	// Arrange alternate observations of the same wait arguments, including malformed input.
	for _, tc := range []struct {
		name     string
		ids      any
		timeout  any
		wantIDs  []string
		wantTime mo.Option[float64]
	}{
		{"decoded strings", []string{" sf-1 ", "", "sf-2"}, int(45), []string{"sf-1", "sf-2"}, mo.Some(45.0)},
		{"decoded JSON", []any{true, "", " sf-1 "}, float64(45), []string{"sf-1"}, mo.Some(45.0)},
		{"integer typed", "sf-1", int64(45), nil, mo.Some(45.0)},
		{"float typed", nil, float32(45), nil, mo.Some(45.0)},
		{"invalid strings", "sf-1", "45", nil, mo.None[float64]()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by projecting the provider's recorded argument shapes.
			var p Projector
			out := p.Apply(makeToolEvent(
				1, 1, execution.ToolCall, "subagent_wait", "wait", "", "",
				map[string]any{"session_ids": tc.ids, "timeout_seconds": tc.timeout}, mo.None[bool](),
			))

			// Assert the display carries only meaningful session IDs and a numeric timeout.
			require.Len(t, out.Patches, 1)
			sub, ok := out.Patches[0].Entry.Subagent.Get()
			require.True(t, ok)
			require.Equal(t, tc.wantIDs, sub.SessionIDs)
			require.Equal(t, tc.wantTime, sub.TimeoutSeconds)
		})
	}
}

// TestSubagentProjectsEmptyListsAndSafeErrors preserves display behavior from recorded tool calls.
func TestSubagentProjectsEmptyListsAndSafeErrors(t *testing.T) {
	t.Parallel()

	// Arrange recorded empty results, a timeout and two kinds of init diagnostics.
	var p Projector
	list := makeToolEvent(1, 1, execution.ToolResult, "subagent_list", "list", "",
		`{"subagents":[]}`, nil, mo.Some(false))
	wait := makeToolEvent(
		2,
		1,
		execution.ToolResult,
		"subagent_wait",
		"wait",
		"",
		`{"results":[],"timed_out":true,"inactive_session_ids":["sf-2"],"notice":"MCP-only prose"}`,
		nil,
		mo.Some(false),
	)
	status := makeToolEvent(3, 1, execution.ToolResult, "subagent_status", "status", "",
		`{"sessions":[]}`, nil, mo.Some(false))
	initObject := makeToolEvent(4, 1, execution.ToolResult, "init", "init-object", "",
		`{"orchestrator_token":"opaque-fixture"}`, nil, mo.Some(true))
	initDiagnostic := makeToolEvent(5, 1, execution.ToolResult, "init", "init-text", "",
		"catalog unavailable\r\nretry later", nil, mo.Some(true))
	waitText := makeToolEvent(6, 1, execution.ToolResult, "subagent_wait", "wait-text", "",
		"unstructured wait result", nil, mo.Some(false))
	waitInvalidAnswer := makeToolEvent(7, 1, execution.ToolResult, "subagent_wait", "wait-invalid", "",
		`{"results":[{"session_id":"sf-1","outcome":"completed","response":false}]}`, nil, mo.Some(false))
	sendEmpty := makeToolEvent(8, 1, execution.ToolResult, "subagent_send", "send-empty", "",
		"", nil, mo.Some(false))

	// Act by projecting these results as if replayed from committed history.
	listEntry := p.Apply(list).Patches[0].Entry
	waitEntry := p.Apply(wait).Patches[0].Entry
	statusEntry := p.Apply(status).Patches[0].Entry
	initEntry := p.Apply(initObject).Patches[0].Entry
	diagnosticEntry := p.Apply(initDiagnostic).Patches[0].Entry
	waitTextEntry := p.Apply(waitText).Patches[0].Entry
	invalidAnswerEntry := p.Apply(waitInvalidAnswer).Patches[0].Entry
	emptySendEntry := p.Apply(sendEmpty).Patches[0].Entry

	// Assert recognized empty collections and semantic warning/failure states.
	listCall := listEntry.Subagent.MustGet()
	require.True(t, listCall.ListParsed)
	require.Empty(t, listCall.ListItems)
	waitCall := waitEntry.Subagent.MustGet()
	require.Equal(t, StatusWarning, waitEntry.Status)
	require.True(t, waitCall.WaitParsed)
	require.True(t, waitCall.WaitTimeout)
	require.Empty(t, waitCall.WaitResults)
	require.Equal(t, []string{"sf-2"}, waitCall.WaitInactiveSessionIDs)
	require.NotContains(t, waitCall.RawResult, "notice")
	statusCall := statusEntry.Subagent.MustGet()
	require.True(t, statusCall.StatusParsed)
	require.Empty(t, statusCall.Sessions)

	// Assert incomplete structured init failures cannot expose a token, while text diagnostics remain intact.
	require.Empty(t, initEntry.Subagent.MustGet().RawResult)
	require.Empty(t, initEntry.Subagent.MustGet().ErrorText)
	require.Equal(t, "catalog unavailable\nretry later", diagnosticEntry.Subagent.MustGet().ErrorText)

	// Assert unstructured text stays visible, a non-text response stays absent, and a bodyless success stays successful.
	require.Equal(t, "unstructured wait result", waitTextEntry.Subagent.MustGet().RawResult)
	require.False(t, waitTextEntry.Subagent.MustGet().WaitParsed)
	invalidAnswer := invalidAnswerEntry.Subagent.MustGet()
	require.True(t, invalidAnswer.WaitParsed)
	require.Len(t, invalidAnswer.WaitResults, 1)
	require.True(t, invalidAnswer.WaitResults[0].Response.IsAbsent())
	require.Equal(t, StatusSuccess, emptySendEntry.Status)
	require.Empty(t, emptySendEntry.Subagent.MustGet().RawResult)
}

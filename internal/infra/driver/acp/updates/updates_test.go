//go:build !integration

package updates_test

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// TestToolTitles checks identity and context across ACP calls and title-only updates.
func TestToolTitles(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		input, tool, subject string
	}{
		{`"title":"\"repo\" on Web","kind":"search","rawInput":{"query":"\"repo\"" }`, "search", `"repo"`},
		{`"title":"Reading the workspace"`, "tool", "Reading the workspace"},
		{`"title":"README.md","kind":"read","rawInput":{"path":"/repo/README.md"}`, "read", "/repo/README.md"},
		{`"title":"read_file","kind":"read"`, "read_file", ""},
		{`"title":"pwd","kind":"execute","rawInput":{"command":"pwd"}`, "execute", "pwd"},
		{`"title":"C:\\work\\repo","kind":"read"`, "read", `C:\work\repo`},
	} {
		// Arrange a fresh ACP call without a vendor profile.
		c := updates.NewCoalescer(nil, nil, nil)
		const start = `{"update":{"sessionUpdate":"tool_call","toolCallId":"a",`

		// Act on the call and a status-only title.
		call := c.Handle(jsontext.Value(start+tc.input+"}}"), true)
		end := c.Handle(
			jsontext.Value(
				`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"a","title":"Done","status":"completed"}}`,
			),
			true,
		)

		// Assert the label is stable even when the subject is not repeated.
		require.Len(t, call.Outputs, 1)
		require.Equal(t, tc.tool, call.Outputs[0].Tool)
		require.Equal(t, tc.subject, call.Outputs[0].Subject)
		require.Len(t, end.Outputs, 1)
		require.Equal(t, tc.tool, end.Outputs[0].Tool)
	}
}

// TestCoalescerBlockTransitionsAndTools verifies chunk coalescing, tool normalization, and idle filtering.
func TestCoalescerBlockTransitionsAndTools(t *testing.T) {
	t.Parallel()

	// Arrange a coalescer with a custom tool normalizer and retry-notice block filter.
	c := updates.NewCoalescer(
		func(p updates.ToolCallPayload) updates.ToolCallPayload {
			if cmd, ok := p.Args["CommandLine"].(string); ok {
				p.Args["command"] = cmd
			}
			return p
		},
		nil,
		func() updates.BlockFilter {
			return func(kind execution.OutputKind, text string) (string, bool) {
				if kind == execution.Text && text == "skip-me" {
					return "", false
				}
				return text, true
			}
		},
	)

	// Act and assert: an empty replacement completes discovery for its session only.
	c.Handle(
		jsontext.Value(
			`{"sessionId":"s2","update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}`,
		),
		false,
	)
	require.NotNil(t, c.Commands("s2"))
	require.Nil(t, c.Commands("s1"))

	// Act: receive native commands before the turn starts.
	commands := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"available_commands_update",`+
			`"availableCommands":[{"name":"help","description":"  Show available commands  "}]}}`,
	), false)

	// Assert: setup updates cache commands and descriptions only for their session without emitting progress.
	require.Empty(t, commands)
	require.True(t, c.IsCommand("s1", "/help"))
	require.False(t, c.IsCommand("s2", "/help"))
	require.Equal(
		t,
		[]updates.AvailableCommand{{Name: "help", Description: "Show available commands"}},
		c.Commands("s1"),
	)

	// Act: idle unsolicited updates are ignored.
	idleEv := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"idle"}}}`,
	), false)
	require.Empty(t, idleEv.Outputs)

	// Act: contiguous thinking chunks coalesce until text arrives.
	ev1 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"step "}}}`,
	), true)
	ev2 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"one"}}}`,
	), true)
	require.Empty(t, ev1.Outputs)
	require.Empty(t, ev2.Outputs)

	// Act: text chunk flushes thinking block.
	ev3 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"skip-me"}}}`,
	), true)
	require.Len(t, ev3.Outputs, 1)
	require.Equal(t, execution.Thinking, ev3.Outputs[0].Kind)
	require.Equal(t, "step one", ev3.Outputs[0].Text)

	// Act: tool_call flushes filtered text (dropped) and emits normalized ToolCall with Subject.
	toolCallJSON := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1",` +
		`"title":"run_command","rawInput":{"CommandLine":"ls -la"}}}`
	ev4 := c.Handle(jsontext.Value(toolCallJSON), true)
	require.Len(t, ev4.Outputs, 1)
	require.Equal(t, execution.ToolCall, ev4.Outputs[0].Kind)
	require.Equal(t, "run_command", ev4.Outputs[0].Tool)
	require.Equal(t, "tc-1", ev4.Outputs[0].ToolID)
	require.Equal(t, "ls -la", ev4.Outputs[0].Subject)

	// Act: in_progress tool_call_update emits nothing; completed emits ToolResult with tracked tool name.
	ev5 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"in_progress"}}`,
	), true)
	require.Empty(t, ev5.Outputs)

	toolResultJSON := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1",` +
		`"status":"completed","rawOutput":"ok"}}`
	ev6 := c.Handle(jsontext.Value(toolResultJSON), true)
	require.Len(t, ev6.Outputs, 1)
	require.Equal(t, execution.ToolResult, ev6.Outputs[0].Kind)
	require.Equal(t, "run_command", ev6.Outputs[0].Tool)
	require.Equal(t, "ok", ev6.Outputs[0].Text)
	require.False(t, ev6.Outputs[0].Failed)

	// Act: text chunks followed by usage_update flush and signal StepBoundary.
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello "}}}`,
	), true)
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"world"}}}`,
	), true)
	ev7 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"usage_update"}}`,
	), true)

	// Assert coalesced text and accumulated response.
	require.True(t, ev7.StepBoundary)
	require.Len(t, ev7.Outputs, 1)
	require.Equal(t, execution.Text, ev7.Outputs[0].Kind)
	require.Equal(t, "Hello world", ev7.Outputs[0].Text)
	require.Equal(t, "Hello world", c.AccumulatedText())
}

// TestCoalescerInitialTerminalToolCallAndPartialPatches verifies tool call terminal status and patch merging.
func TestCoalescerInitialTerminalToolCallAndPartialPatches(t *testing.T) {
	t.Parallel()

	// Arrange a coalescer.
	c := updates.NewCoalescer(nil, nil, nil)

	// Act: initial tool_call already has status=completed and rawOutput.
	immediateJSON := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-imm",` +
		`"title":"read_file","status":"completed","rawInput":{"path":"a.go"},"rawOutput":"file-body"}}`
	ev1 := c.Handle(jsontext.Value(immediateJSON), true)

	// Assert both ToolCall and ToolResult are emitted immediately.
	require.Len(t, ev1.Outputs, 2)
	require.Equal(t, execution.ToolCall, ev1.Outputs[0].Kind)
	require.Equal(t, "a.go", ev1.Outputs[0].Subject)
	require.Equal(t, execution.ToolResult, ev1.Outputs[1].Kind)
	require.Equal(t, "read_file", ev1.Outputs[1].Tool)
	require.Equal(t, "file-body", ev1.Outputs[1].Text)
	require.False(t, ev1.Outputs[1].Failed)

	// Act: duplicate terminal tool_call_update for already-settled tc-imm emits nothing.
	dupJSON := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-imm",` +
		`"status":"completed","rawOutput":"ignored"}}`
	require.Empty(t, c.Handle(jsontext.Value(dupJSON), true).Outputs)

	// Act: non-terminal tool_call -> intermediate output patch -> status-only failed completion.
	call2 := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-patch","title":"bash"}}`
	require.Len(t, c.Handle(jsontext.Value(call2), true).Outputs, 1)

	patchOut := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-patch",` +
		`"status":"in_progress","rawOutput":"stderr: boom"}}`
	require.Empty(t, c.Handle(jsontext.Value(patchOut), true).Outputs)

	statusOnly := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-patch",` +
		`"status":"failed"}}`
	evFail := c.Handle(jsontext.Value(statusOnly), true)

	// Assert failed ToolResult carries the merged output from the earlier patch.
	require.Len(t, evFail.Outputs, 1)
	require.Equal(t, execution.ToolResult, evFail.Outputs[0].Kind)
	require.Equal(t, "bash", evFail.Outputs[0].Tool)
	require.Equal(t, "stderr: boom", evFail.Outputs[0].Text)
	require.True(t, evFail.Outputs[0].Failed)

	// Act: rawOutput recorded earlier must not be erased by a later content-only update (e.g. content: []).
	call3 := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-keep","title":"grep"}}`
	require.Len(t, c.Handle(jsontext.Value(call3), true).Outputs, 1)

	patchRaw := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-keep",` +
		`"status":"in_progress","rawOutput":"matched-line"}}`
	require.Empty(t, c.Handle(jsontext.Value(patchRaw), true).Outputs)

	patchContentOnly := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-keep",` +
		`"status":"completed","content":[]}}`
	evKeep := c.Handle(jsontext.Value(patchContentOnly), true)

	// Assert preserved rawOutput is emitted on completion.
	require.Len(t, evKeep.Outputs, 1)
	require.Equal(t, execution.ToolResult, evKeep.Outputs[0].Kind)
	require.Equal(t, "matched-line", evKeep.Outputs[0].Text)
	require.False(t, evKeep.Outputs[0].Failed)
}

// TestCoalescerToolResultNormalizer verifies structured rawOutput normalization on initial and update completions.
func TestCoalescerToolResultNormalizer(t *testing.T) {
	t.Parallel()

	// Arrange a coalescer with a result normalizer that formats JSON objects and leaves strings untouched.
	norm := func(payload updates.ToolResultPayload) updates.NormalizedToolResult {
		raw := payload.Raw
		if raw.Kind() != jsontext.KindBeginObject {
			return updates.NormalizedToolResult{}
		}
		return updates.NormalizedToolResult{
			Text:   "normalized-obj:" + string(raw),
			Output: "",
			Failed: false,
		}
	}
	c := updates.NewCoalescer(nil, norm, nil)

	// Act: terminal initial tool_call with structured object rawOutput.
	initObj := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-obj-1",` +
		`"title":"run","status":"completed","rawOutput":{"combinedOutput":"ok","exitCode":0}}}`
	ev1 := c.Handle(jsontext.Value(initObj), true)

	// Assert normalized structured output is emitted on immediate terminal tool_call.
	require.Len(t, ev1.Outputs, 2)
	require.Equal(t, `normalized-obj:{"combinedOutput":"ok","exitCode":0}`, ev1.Outputs[1].Text)

	// Act: terminal tool_call_update with structured object rawOutput and plain string fallback.
	call2 := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-obj-2","title":"run"}}`
	require.Len(t, c.Handle(jsontext.Value(call2), true).Outputs, 1)
	updObj := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-obj-2",` +
		`"status":"completed","rawOutput":{"combined_output":"done","exit_code":1}}}`
	ev2 := c.Handle(jsontext.Value(updObj), true)
	require.Len(t, ev2.Outputs, 1)
	require.Equal(t, `normalized-obj:{"combined_output":"done","exit_code":1}`, ev2.Outputs[0].Text)

	// Act: plain string rawOutput bypasses object normalizer and stays unchanged.
	plainCall := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-str",` +
		`"title":"read","status":"completed","rawOutput":"plain text"}}`
	ev3 := c.Handle(jsontext.Value(plainCall), true)
	require.Len(t, ev3.Outputs, 2)
	require.Equal(t, "plain text", ev3.Outputs[1].Text)
}

// TestCoalescerPrepareRetryPreservesAnswersAndResetsFilter verifies retry preparation keeps text and resets filters.
func TestCoalescerPrepareRetryPreservesAnswersAndResetsFilter(t *testing.T) {
	t.Parallel()

	// Arrange a coalescer whose block filter counts instantiations and suppresses "DROP".
	filterCreations := 0
	newFilter := func() updates.BlockFilter {
		filterCreations++
		return func(kind execution.OutputKind, text string) (string, bool) {
			if kind == execution.Text && text == "DROP" {
				return "", false
			}
			return text, true
		}
	}
	c := updates.NewCoalescer(nil, nil, newFilter)
	c.Reset()
	require.Equal(t, 2, filterCreations)

	// Act: emit first answer chunk, flush it, buffer an un-flushed chunk, then prepare a retry and emit second answer.
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part 1"}}}`,
	), true)
	flushed1 := c.Flush()
	require.Len(t, flushed1, 1)
	require.Equal(t, "part 1", flushed1[0].Text)

	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"DROP"}}}`,
	), true)
	c.PrepareRetry()

	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part 2"}}}`,
	), true)
	flushed2 := c.Flush()

	// Assert a fresh block filter was created, pending buffer was cleared, and both parts remain in AccumulatedText.
	require.Equal(t, 3, filterCreations)
	require.Len(t, flushed2, 1)
	require.Equal(t, "part 2", flushed2[0].Text)
	require.Equal(t, "part 1\npart 2", c.AccumulatedText())
}

// TestCoalescerResetForSteerPreservesUnfinishedToolPriorTurns verifies unfinished tool calls survive delegated steers
// with accurate prior-turn offsets while settled tools and orphan patches are ignored.
func TestCoalescerResetForSteerPreservesUnfinishedToolPriorTurns(t *testing.T) {
	t.Parallel()

	// Arrange a coalescer with one settled tool, one unfinished tool, and two accumulated answer blocks.
	c := updates.NewCoalescer(nil, nil, nil)
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old1"}}}`,
	), true)
	c.Flush()
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old2"}}}`,
	), true)
	c.Flush()
	require.Equal(t, 2, c.AnswerCount())
	require.Equal(t, "old2", c.AccumulatedTextFrom(1))
	require.Empty(t, c.AccumulatedTextFrom(2))

	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
			`"toolCallId":"done-1","title":"read","status":"completed","rawOutput":"ok"}}`,
	), true)
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
			`"toolCallId":"open-1","title":"bash","status":"in_progress"}}`,
	), true)
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
			`"toolCallId":"open-2","title":"grep","status":"in_progress"}}`,
	), true)

	// Act: cross first steer reset, emit current-turn text and settle open-1, then cross a second steer and settle open-2.
	c.ResetForSteer()
	require.Equal(t, 0, c.AnswerCount())
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn2-text"}}}`,
	), true)
	ev1 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"open-1","status":"completed","rawOutput":"out1"}}`,
	), true)
	dup1 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"open-1","status":"completed","rawOutput":"dup"}}`,
	), true)
	staleDone := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"done-1","status":"completed","rawOutput":"stale"}}`,
	), true)
	orphan := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"never-seen","status":"completed","rawOutput":"orphan"}}`,
	), true)

	c.ResetForSteer()
	ev2 := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"open-2","status":"failed","rawOutput":"err2"}}`,
	), true)

	// Assert turn-2 text keeps PriorTurn 0, open-1 gets 1, open-2 gets 2, and stale/orphan patches emit nothing.
	require.Len(t, ev1.Outputs, 2)
	require.Equal(t, execution.Text, ev1.Outputs[0].Kind)
	require.Equal(t, int64(0), ev1.PriorTurn(0))
	require.Equal(t, execution.ToolResult, ev1.Outputs[1].Kind)
	require.Equal(t, "out1", ev1.Outputs[1].Text)
	require.Equal(t, int64(1), ev1.PriorTurn(1))
	require.Empty(t, dup1.Outputs)
	require.Empty(t, staleDone.Outputs)
	require.Empty(t, orphan.Outputs)

	require.Len(t, ev2.Outputs, 1)
	require.Equal(t, execution.ToolResult, ev2.Outputs[0].Kind)
	require.True(t, ev2.Outputs[0].Failed)
	require.Equal(t, "err2", ev2.Outputs[0].Text)
	require.Equal(t, int64(2), ev2.PriorTurn(0))

	// Act: PrepareRetry retains unfinished inherited calls without advancing their prior-turn offset,
	// while dropping current-turn calls, and Reset clears all calls for a new independent turn.
	c.Reset()
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
			`"toolCallId":"inh-1","title":"bash","status":"in_progress"}}`,
	), true)
	c.ResetForSteer()
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
			`"toolCallId":"cur-1","title":"read","status":"in_progress"}}`,
	), true)
	c.PrepareRetry()
	evInh := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"inh-1","status":"completed","rawOutput":"inherited-ok"}}`,
	), true)
	evCur := c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
			`"toolCallId":"cur-1","status":"completed","rawOutput":"dropped"}}`,
	), true)

	// Assert inh-1 stayed correlated at PriorTurn 1 across PrepareRetry while cur-1 was cleared.
	require.Len(t, evInh.Outputs, 1)
	require.Equal(t, "inherited-ok", evInh.Outputs[0].Text)
	require.Equal(t, int64(1), evInh.PriorTurn(0))
	require.Empty(t, evCur.Outputs)
}

// TestCoalescerPeekOpenText verifies reading unfinished raw text without flushing or splitting prose.
func TestCoalescerPeekOpenText(t *testing.T) {
	t.Parallel()

	// Arrange a streaming coalescer with one completed block and one still-open text block.
	c := updates.NewCoalescer(nil, nil, nil)
	c.StreamChunks = true
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"first"}}}`,
	), true)
	c.Flush()
	require.Empty(t, c.PeekOpenText())
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hmm"}}}`,
	), true)
	require.Empty(t, c.PeekOpenText())
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"open-"}}}`,
	), true)

	// Act by peeking before streaming the remainder of the open block.
	peeked := c.PeekOpenText()
	c.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"tail"}}}`,
	), true)
	c.Flush()

	// Assert peek saw only the unfinished text without mutating the open buffer or splitting LastAnswer.
	require.Equal(t, "open-", peeked)
	require.Empty(t, c.PeekOpenText())
	require.Equal(t, "open-tail", c.LastAnswer())
	require.Equal(t, "first\nopen-tail", c.AccumulatedText())
}

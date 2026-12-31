//go:build !integration

package memory

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// TestSpeakerBoundary checks a truncation marker that falls between two assistant messages.
func TestSpeakerBoundary(t *testing.T) {
	t.Parallel()
	// Arrange a first message filling exactly the opening budget including its role label.
	var first, last historyBlock
	first.kind, last.kind = memory.BlockAssistant, memory.BlockAssistant
	first.text = strings.Repeat("a", (8192-len("[…]"))/3-len("assistant: ")-1)
	last.text = strings.Repeat("b", 9000) + "?"
	// Act
	got := suggestionProse([]historyBlock{first, first, last})
	// Assert the marker and repeated role label fit without sacrificing the final question.
	require.LessOrEqual(t, len(got), 8192)
	require.Contains(t, got, "[…]")
	require.True(t, strings.HasSuffix(got, "?"))
}

// TestSuggestionTurn keeps the reply and failure visible after an oversized paste.
func TestSuggestionTurn(t *testing.T) {
	t.Parallel()
	// Arrange snapshots interleaved with private reasoning and verbose tools.
	user := testItem(
		1,
		execution.InputSent,
		"user",
		"question sfo_hidden data:image/png;base64,QQ== "+strings.Repeat("界", 5000)+" user end",
	)
	thought := testItem(2, execution.EventKind(execution.Thinking), "reason", "private")
	tool := testItem(3, execution.EventKind(execution.ToolResult), "tool", "verbose")
	reply := testItem(4, execution.EventKind(execution.Text), "reply", "answer"+strings.Repeat("文", 5000))
	last := testItem(5, execution.EventKind(execution.Text), "last", "final question")
	end := testItem(6, execution.TurnFinished, "finish", "")
	end.Outcome, end.Item.Diagnostic = mo.Some(execution.Failed), "timeout sfo_hidden"
	attempt := testAttempt(1, user, thought, tool, reply, last, end)
	attempt.Outcome = end.Outcome
	// Act on the complete attempt.
	got := suggestionTurn(&attempt, nil)
	// Assert bounded, stable, sanitized prose and an independent outcome.
	require.True(t, utf8.ValidString(got))
	require.LessOrEqual(t, len(got), 12<<10+64)
	require.InDelta(t, 4096, strings.Count(got, "界")*3, 128)
	require.InDelta(t, 8192, strings.Count(got, "文")*3, 128)
	require.Equal(t, 2, strings.Count(got, "[…]"))
	for _, fragment := range []string{"question", "user end", "answer", "final question", "failed", "timeout"} {
		require.Contains(t, got, fragment)
	}
	for _, fragment := range []string{"sfo_hidden", "QQ==", "private", "verbose"} {
		require.NotContains(t, got, fragment)
	}
}

// TestManagedAssembly mirrors rendered thinking snapshots, steering, and bodyless settlements.
func TestManagedAssembly(t *testing.T) {
	t.Parallel()
	// Arrange leading white space and a replacement that removes an established row.
	blank := testItem(1, execution.EventKind(execution.Thinking), "thought", " ")
	first := testItem(2, execution.EventKind(execution.Thinking), "thought", "old")
	erase := testItem(3, execution.EventKind(execution.Thinking), "thought", "")
	replacement := testItem(4, execution.EventKind(execution.Thinking), "thought", "new")
	following := testItem(5, execution.EventKind(execution.Thinking), "thought", " text")
	blank.Item.Delta, first.Item.Delta, replacement.Item.Delta, following.Item.Delta = true, true, true, true
	steer := testItem(6, execution.SteerPosted, "thought", "keep going")
	ordinary := testItem(8, execution.OrdinaryPosted, "thought", "save this too")
	ordinary.Item.Diagnostic = "delivery failed"
	settle := testItem(7, execution.TurnFinished, "thought", "")
	settle.Outcome = mo.Some(execution.Completed)
	open := ManagedAttempt{
		ID:            2,
		Outcome:       mo.None[execution.Outcome](),
		Items:         []ManagedItem{testItem(8, execution.EventKind(execution.Text), "open", "live")},
		Calls:         nil,
		WorkflowCalls: nil,
	}
	source := ManagedConversation{
		Conversation:     testConversation("orch-1", "work"),
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts: []ManagedAttempt{
			testAttempt(1, blank, first, erase, replacement, following, steer, settle, ordinary), open,
		},
	}
	// Act under both selection policies.
	index, local := assembleManaged(source, true), assembleManaged(source, false)
	// Assert the replacement has its own first visible cursor and the settlement is independent.
	require.Len(t, index.turns, 1)
	require.Len(t, local.turns, 2)
	blocks := index.turns[0].blocks
	require.Len(t, blocks, 4)
	require.Equal(t, int64(4), blocks[0].cursor)
	require.Equal(t, "new text", blocks[0].text)
	require.Equal(t, memory.BlockUser, blocks[1].kind)
	require.Equal(t, "keep going", blocks[1].text)
	require.Equal(t, memory.BlockOutcome, blocks[2].kind)
	require.Equal(t, int64(7), blocks[2].cursor)
	require.Equal(t, int64(6), blocks[1].cursor)
	require.Equal(t, int64(8), blocks[3].cursor)
	require.Equal(t, memory.BlockUser, blocks[3].kind)
	require.Equal(t, "save this too", blocks[3].text)
}

// TestManagedEchoes verifies a child marker and omission of a matched no-effect workflow echo.
func TestManagedEchoes(t *testing.T) {
	t.Parallel()
	// Arrange exact journal evidence for delegation and a committed workflow without a card.
	start := testItem(8, execution.EventKind(execution.ToolResult), "native-start", "")
	start.Item.Tool, start.Item.ToolID, start.Item.ToolServer = delegation.Start, "start", client.SubfleetServerKey
	start.Item.ToolOutput = `{"session_id":"sf-1"}`
	workflowEcho := testItem(12, execution.EventKind(execution.ToolResult), "native-workflow", "never-visible")
	workflowEcho.Item.Tool, workflowEcho.Item.ToolID = "workflow_exit", "exit"
	workflowEcho.Item.ToolServer = client.SubfleetServerKey
	var action delegation.Action
	action.ID, action.Tool, action.TargetID, action.TargetLocalID = "spawn", delegation.Start, mo.Some(
		"sf-7",
	), mo.Some(
		"sf-1",
	)
	action.Invoked = 10
	attempt := testAttempt(1, start, workflowEcho)
	attempt.Calls = []ManagedCall{{Cursor: 10, Action: action}}
	attempt.WorkflowCalls = []ManagedWorkflowCall{
		{
			ID:           "flow",
			Tool:         "workflow_exit",
			Admission:    11,
			EffectCursor: mo.None[int64](),
			Effect:       mo.None[workflow.Event](),
			Committed:    true,
			Diagnostic:   "",
		},
	}
	// Act by assembling settled memory.
	blocks := managedBlocks(&attempt, true)
	// Assert no hit uses either invisible native cursor and a child marker carries both locators.
	require.NotEmpty(t, blocks)
	for i := range blocks {
		require.Equal(t, int64(10), blocks[i].cursor)
		require.NotContains(t, blocks[i].text, "never-visible")
	}
	require.Equal(t, mo.Some(memory.EncodeRef("sf-7", true)), blocks[0].child)
}

// TestDelegatedAssembly keeps a folded result on the owning call's finalized nonzero slot.
func TestDelegatedAssembly(t *testing.T) {
	t.Parallel()
	// Arrange a hidden thinking row and a folded tool result on a later cursor.
	thinking := delegatedOutput(1, execution.Thinking, "", " ")
	call := delegatedOutput(2, execution.ToolCall, "invocation", "")
	result := delegatedOutput(3, execution.ToolResult, "invocation", strings.Repeat("tool output ", 200))
	orphan := delegatedOutput(4, execution.ToolResult, "orphan", "detail only 🧪")
	source := DelegatedConversation{
		Conversation: testConversation("sf-1", "work"),
		Watermark:    Watermark{},
		Events:       []execution.HistoryEvent{thinking, call, result, orphan},
		Positions: map[int64]transcript.SessionPosition{
			1: {Cursor: 11, Settlement: mo.None[execution.Outcome]()},
			2: {Cursor: 11, Settlement: mo.None[execution.Outcome]()},
			3: {Cursor: 12, Settlement: mo.None[execution.Outcome]()},
			4: {Cursor: 13, Settlement: mo.None[execution.Outcome]()},
		},
		Actions:     nil,
		Points:      nil,
		Settlements: nil,
	}
	// Act by replaying the complete delegated interval.
	turns := assembleDelegated(source, true).turns
	// Assert paired and Detail-only outputs preserve full text with final row coordinates.
	require.Len(t, turns, 1)
	var outputs []historyBlock
	for _, block := range turns[0].blocks {
		if block.kind == memory.BlockToolOutput {
			outputs = append(outputs, block)
		}
	}
	require.Len(t, outputs, 2)
	require.Equal(t, int64(11), outputs[0].cursor)
	require.Equal(t, 1, outputs[0].slot)
	require.Equal(t, result.Facts.Text.OrEmpty(), outputs[0].text)
	require.Equal(t, int64(13), outputs[1].cursor)
	require.Equal(t, orphan.Facts.Text.OrEmpty(), outputs[1].text)
}

// TestDelegatedEchoesAndLocalPolicy checks verified anchors and separation of local-only output.
func TestDelegatedEchoesAndLocalPolicy(t *testing.T) {
	t.Parallel()
	// Arrange prompt and thinking rows, journal actions, workflow effects and visible memory output.
	var wf workflow.Event
	wf.Kind, wf.RunID, wf.Reason = workflow.EventExit, "opaque", mo.Some("workflow finished")
	prompt := delegatedOutput(1, execution.Text, "", "")
	prompt.Kind, prompt.Facts.Prompt = execution.TurnAccepted, mo.Some("prompt")
	thought := delegatedOutput(2, execution.Thinking, "", "thinking")
	hidden := canonicalToolResult(3, delegation.Send, "call", `{"value":"send result"}`)
	hidden.Facts.ToolArgs = map[string]any{"session_id": "sf-1", "message": "sent"}
	flowEcho := canonicalToolResult(4, "workflow_exit", "flow", `{"run_id":"opaque","message":"exit result"}`)
	flowEcho.Facts.ToolArgs = map[string]any{"run_id": "opaque"}
	card := delegatedOutput(5, execution.Text, "", "")
	card.Kind, card.Facts.Workflow = execution.WorkflowEvent, mo.Some(wf)
	memoryOutput := canonicalToolResult(6, "memory_get", "memory", "visible memory output")
	inspect := canonicalToolResult(
		7,
		"workflow_inspect",
		"read",
		`{"run_id":"opaque","workflow_id":"flow","stage":{"id":"done","goal":"Finish work"}}`,
	)
	init := canonicalToolResult(8, "init", "init", `{"orchestrator_token":"sfo_never_raw"}`)
	var action delegation.Action
	action.ID, action.Tool, action.CallerPrompt, action.TargetLocalID = "verified", delegation.Send, mo.Some(
		int64(1),
	), mo.Some(
		"sf-1",
	)
	positions := make(map[int64]transcript.SessionPosition)
	for i := range 8 {
		n := int64(i + 1)
		positions[n] = transcript.SessionPosition{
			Cursor:     n + 10,
			Settlement: mo.None[execution.Outcome](),
		}
	}
	source := DelegatedConversation{
		Conversation: testConversation("sf-7", "work"),
		Watermark:    Watermark{},
		Events:       []execution.HistoryEvent{prompt, thought, hidden, flowEcho, card, memoryOutput, inspect, init},
		Positions:    positions,
		Actions:      []delegation.Action{action},
		Points: []transcript.SessionPoint{
			{Cursor: 12, ID: action.ID, Seq: 0, CreatedAt: time.Unix(12, 0), Kind: execution.Output},
			{Cursor: 19, ID: "child", Seq: 14, CreatedAt: time.Unix(19, 0), Kind: execution.TurnFinished},
		},
		Settlements: map[ChildPointKey]ChildSettlement{
			{SessionID: "child", Seq: 14}: {
				Prompt: 1, Outcome: execution.Completed, StoppedBy: mo.None[string](),
				Response: mo.Some("child result"), Error: mo.None[string](),
			},
		},
	}
	// Act by assembling the once-stable timeline under both policies.
	indexed, local := assembleDelegated(source, true), assembleDelegated(source, false)
	// Assert echo content lands on the verified journal slot or the visible workflow cursor.
	require.Len(t, indexed.turns, 1)
	blocks := indexed.turns[0].blocks
	send := blockWithText(t, blocks, "send result")
	exit := blockWithText(t, blocks, "exit result")
	require.EqualValues(t, 12, send.cursor)
	require.Equal(t, 1, send.slot)
	require.EqualValues(t, 15, exit.cursor)
	require.EqualValues(t, 19, blockWithText(t, blocks, "child result").cursor)
	require.EqualValues(t, 16, blockWithText(t, local.turns[0].blocks, "visible memory output").cursor)
	require.EqualValues(t, 17, blockWithText(t, blocks, "Finish work").cursor)
	for _, block := range blocks {
		require.NotContains(t, block.text, "visible memory output")
		require.NotContains(t, block.text, "sfo_never_raw")
		require.NotContains(t, block.text, "opaque")
	}
}

// TestManagedWorkflowEchoMapsToEffect retains a committed workflow echo only on its visible card.
func TestManagedWorkflowEchoMapsToEffect(t *testing.T) {
	t.Parallel()
	// Arrange a result whose verified workflow effect was recorded on a separate row.
	echo := testItem(2, execution.EventKind(execution.ToolResult), "echo", "committed result")
	echo.Item.Tool, echo.Item.ToolID, echo.Item.ToolServer = "workflow_exit", "exit", client.SubfleetServerKey
	echo.Item.ToolArgs = map[string]any{"run_id": "private"}
	var effect workflow.Event
	effect.RunID, effect.Kind, effect.Reason = "private", workflow.EventExit, mo.Some("done")
	visible := testItem(3, execution.WorkflowEvent, "card", "")
	visible.Workflow = mo.Some(effect)
	attempt := testAttempt(1, echo, visible)
	attempt.WorkflowCalls = []ManagedWorkflowCall{{
		ID: "flow", Tool: "workflow_exit", Admission: 1, EffectCursor: mo.Some(int64(3)),
		Effect: mo.Some(effect), Committed: true, Diagnostic: "",
	}}
	// Act by projecting the settled attempt.
	blocks := managedBlocks(&attempt, true)
	// Assert both result and authored workflow card target the effect, with no raw coordinates.
	require.EqualValues(t, 3, blockWithText(t, blocks, "committed result").cursor)
	require.EqualValues(t, 3, blockWithText(t, blocks, "done").cursor)
	for _, block := range blocks {
		require.NotContains(t, block.text, "private")
	}
}

// blockWithText selects the uniquely identified verbatim evidence asserted by a test scenario.
func blockWithText(t *testing.T, blocks []historyBlock, query string) historyBlock {
	t.Helper()
	for _, block := range blocks {
		if strings.Contains(block.text, query) {
			return block
		}
	}
	t.Fatalf("no matching block for %q", query)
	return historyBlock{}
}

// canonicalToolResult uses a driver-normalized server and tool identity.
func canonicalToolResult(seq int64, name, id, text string) execution.HistoryEvent {
	event := delegatedOutput(seq, execution.ToolResult, id, text)
	event.Facts.ToolServer, event.Facts.ToolName = mo.Some(client.SubfleetServerKey), mo.Some(name)
	return event
}

// TestManagedDeltasKeepVisibleInputsAndResults checks admission updates and result-only delta accumulation.
func TestManagedDeltasKeepVisibleInputsAndResults(t *testing.T) {
	t.Parallel()
	// Arrange delivered input, an empty acknowledgment, and one tool result streamed in two pieces.
	prompt := testItem(1, execution.InputSent, "user", "original prompt")
	ack := testItem(2, execution.TurnAccepted, "user", "")
	call := testItem(3, execution.EventKind(execution.ToolCall), "call", "summary")
	call.Item.Tool, call.Item.ToolID = "shell", "invocation"
	first := testItem(4, execution.EventKind(execution.ToolResult), "first", "ignored wrapper")
	first.Item.ToolID, first.Item.ToolOutput, first.Item.Delta = "invocation", "piece ", true
	second := testItem(5, execution.EventKind(execution.ToolResult), "second", "also ignored")
	second.Item.ToolID, second.Item.ToolOutput, second.Item.Delta = "invocation", "two", true
	other := testItem(6, execution.SessionSuspended, "lifecycle", "routine")
	attempt := testAttempt(1, prompt, ack, call, first, second, other)
	// Act by folding both invocation and result updates.
	blocks := managedBlocks(&attempt, true)
	// Assert the original prompt survives admission; the tool result contains only the two normalized deltas.
	require.Len(t, blocks, 3)
	require.EqualValues(t, 1, blockWithText(t, blocks, "original prompt").cursor)
	result := blockWithText(t, blocks, "piece two")
	require.EqualValues(t, 3, result.cursor)
	require.Equal(t, memory.BlockToolOutput, result.kind)
	require.Equal(t, "piece two", result.text)
}

// delegatedOutput is a native event with minimal tool or text evidence.
func delegatedOutput(seq int64, kind execution.OutputKind, id, text string) execution.HistoryEvent {
	var event execution.HistoryEvent
	event.Kind, event.Seq, event.PromptNumber, event.CreatedAt = execution.Output, seq, 1, time.Unix(seq, 0)
	event.Facts.OutputKind, event.Facts.Text = mo.Some(kind), mo.Some(text)
	event.Facts.ToolCallID, event.Facts.ToolName = mo.EmptyableToOption(id), mo.TupleToOption("tool", id != "")
	return event
}

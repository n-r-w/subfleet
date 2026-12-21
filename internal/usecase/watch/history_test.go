//go:build !integration

package watch

import (
	"strings"
	"testing"
	"time"

	"charm.land/glamour/v2"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

func testToolFacts(
	kind execution.OutputKind,
	tool, toolID, subject, text string,
	args map[string]any,
	isError mo.Option[bool],
) execution.HistoryFacts {
	return execution.HistoryFacts{
		ToolServer:       mo.None[string](),
		ToolOutput:       mo.None[string](),
		StoppedBy:        mo.None[string](),
		BackendID:        mo.None[string](),
		PaneScreen:       mo.None[string](),
		HandlerID:        mo.None[string](),
		InstalledVersion: mo.None[string](),
		ToolArgs:         args,
		Detail:           mo.None[string](),
		Failure:          mo.None[execution.HistoryFailure](),
		Failed:           isError,
		OutputKind:       mo.Some(kind),
		Outcome:          mo.None[execution.Outcome](),
		Prompt:           mo.None[string](),
		Response:         mo.None[string](),
		ToolSubject:      mo.Some(subject),
		Text:             mo.Some(text),
		ToolName:         mo.Some(tool),
		ToolCallID:       mo.Some(toolID),
		Workflow:         mo.None[workflow.Event](),
	}
}

// TestHistoryRevisionsAndTokenRedaction checks incremental vs reflow revisions, workflow storage, and token redaction.
func TestHistoryRevisionsAndTokenRedaction(t *testing.T) {
	t.Parallel()
	// Arrange a history and append a prompt followed by a workflow MCP tool call carrying an orchestrator token.
	var h history
	require.Equal(t, uint64(0), h.Revision())
	require.Equal(t, uint64(0), h.ReflowRevision())

	applyHistoryRecord(&h, 1, execution.TurnAccepted, mo.Some("hello\r\nworld"))
	revAfterPrompt := h.Revision()
	require.Equal(t, uint64(1), revAfterPrompt)
	require.Equal(t, uint64(0), h.ReflowRevision())
	require.Equal(t, "hello\nworld", h.Entries()[0].Detail)

	var call execution.HistoryEvent
	call.Kind, call.PromptNumber = execution.Output, 1
	call.Facts.OutputKind = mo.Some(execution.ToolCall)
	call.Facts.ToolName = mo.Some("workflow_transition")
	call.Facts.ToolServer = mo.Some("subfleet")
	call.Facts.ToolCallID = mo.Some("t-1")
	call.Facts.ToolArgs = map[string]any{
		"orchestrator_token": "sfo_secret",
		"to":                 "verify",
		"nested":             map[string]any{"orchestrator_token": "sfo_nested", "keep": "yes"},
	}
	h.Apply(&call)
	require.Greater(t, h.Revision(), revAfterPrompt)
	require.Equal(t, uint64(0), h.ReflowRevision())
	toolEntry := h.Entries()[1]
	require.Equal(t, viewdata.ToolEntry, toolEntry.Kind)
	require.Equal(t, viewdata.StatusInfo, toolEntry.Status)
	for _, arg := range toolEntry.Args {
		require.NotEqual(t, "orchestrator_token", arg.Key)
		require.NotContains(t, arg.Value, "sfo_secret")
		require.NotContains(t, arg.Value, "sfo_nested")
	}

	// Act by applying the matching workflow event, which suppresses the raw tool call in place.
	var wf execution.HistoryEvent
	wf.Kind, wf.PromptNumber = execution.WorkflowEvent, 1
	wf.Facts.Workflow = mo.Some(workflow.Event{
		RunID:             "run-1",
		WorkflowID:        "coding",
		Revision:          2,
		Kind:              workflow.EventTransition,
		From:              mo.None[workflow.StageRef](),
		To:                mo.None[workflow.StageRef](),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[workflow.StageRef](),
		CreatedAt:         wf.CreatedAt,
	})
	h.Apply(&wf)

	// Assert reflowRevision incremented, the raw tool call is hidden, and workflow event is stored without heading.
	require.Positive(t, h.ReflowRevision())
	require.True(t, h.Entries()[1].Hidden)
	wfEntry := h.Entries()[2]
	require.Equal(t, viewdata.WorkflowEntry, wfEntry.Kind)
	require.Empty(t, wfEntry.Title)
	wfVal, ok := wfEntry.Workflow.Get()
	require.True(t, ok)
	require.Equal(t, "coding", wfVal.WorkflowID)
}

// TestHistoryJoinsToolAndResult updates one tool entry without showing raw terminal instructions.
func TestHistoryJoinsToolAndResult(t *testing.T) {
	t.Parallel()
	// Arrange a committed call with multiline detail and a paired failed result with a terminal control.
	call := execution.HistoryEvent{
		Seq:          1,
		SessionID:    "sf-1",
		PromptNumber: 1,
		Kind:         execution.Output,
		CreatedAt:    time.Time{},
		Facts: execution.HistoryFacts{
			ToolServer:       mo.None[string](),
			ToolOutput:       mo.None[string](),
			StoppedBy:        mo.None[string](),
			BackendID:        mo.None[string](),
			PaneScreen:       mo.None[string](),
			HandlerID:        mo.None[string](),
			InstalledVersion: mo.None[string](),
			ToolArgs:         nil,
			Detail:           mo.None[string](),
			Failure:          mo.None[execution.HistoryFailure](),
			Failed:           mo.None[bool](),
			OutputKind:       mo.Some(execution.ToolCall),
			Outcome:          mo.None[execution.Outcome](),
			Prompt:           mo.None[string](),
			Response:         mo.None[string](),
			ToolSubject:      mo.None[string](),
			Text:             mo.Some("subject\nfull command"),
			ToolName:         mo.Some("inspect"),
			ToolCallID:       mo.Some("call-1"),
			Workflow:         mo.None[workflow.Event](),
		},
	}
	result := call
	result.Seq = 2
	result.Facts.OutputKind = mo.Some(execution.ToolResult)
	result.Facts.ToolName = mo.None[string]()
	result.Facts.Failed = mo.Some(true)
	result.Facts.Text = mo.Some("failed!\x1b[2J")
	var replay history

	// Act by projecting the paired records and drawing the folded view.
	replay.Apply(&call)
	replay.Apply(&result)
	rows := renderHistoryRows(t, &replay, 55, false)
	folded := visibleRows(rows)

	// Assert that one tool row contains the status, compact subject and original failure safely.
	require.Equal(t, 1, strings.Count(folded, "inspect failed"))
	require.Contains(t, folded, "subject")
	require.Contains(t, folded, "failed!")
	require.NotContains(t, folded, "full command")
	for _, row := range rows {
		require.NotContains(t, row, "\x1b[2J")
	}

	// Act by expanding and reflowing the same entry.
	expanded := renderTestHistory(t, &replay, 40, true)
	// Assert that expansion reveals the original detail and retains the one correlated failure.
	require.Contains(t, expanded, "full command")
	require.Equal(t, 1, strings.Count(expanded, "inspect failed"))
}

// TestHistoryRefinedInput checks replacement of provisional arguments in both display modes.
func TestHistoryRefinedInput(t *testing.T) {
	t.Parallel()
	// Arrange a call whose argument object changes before completion.
	var replay history
	var call execution.HistoryEvent
	call.Kind = execution.Output
	call.Facts.OutputKind = mo.Some(execution.ToolCall)
	call.Facts.ToolCallID = mo.Some("id")
	call.Facts.ToolSubject = mo.Some("draft")
	call.Facts.ToolArgs = map[string]any{"query": "draft"}
	result := call
	result.Facts.OutputKind = mo.Some(execution.ToolResult)
	result.Facts.ToolSubject = mo.Some("final")
	result.Facts.ToolArgs = map[string]any{"query": "final", "scope": "all"}
	result.Facts.Text = mo.Some("found")

	// Act: settle the existing row.
	replay.Apply(&call)
	replay.Apply(&result)
	// Assert the compact preview reflects the final query.
	require.Contains(t, renderTestHistory(t, &replay, 55, false), "final")

	// Act: expand the same row.
	expanded := renderTestHistory(t, &replay, 55, true)
	// Assert the final object replaces the draft and retains the result.
	require.NotContains(t, expanded, "draft")
	require.Contains(t, expanded, "all")
	require.Contains(t, expanded, "found")
}

// TestHistoryCorrelatesReusedID matches each result to the prompt that recorded its call.
func TestHistoryCorrelatesReusedID(t *testing.T) {
	t.Parallel()
	// Arrange two pending calls with the same native ID in different recorded prompts.
	var replay history
	var call execution.HistoryEvent
	call.Kind = execution.Output
	call.PromptNumber = 1
	call.Facts.OutputKind = mo.Some(execution.ToolCall)
	call.Facts.ToolCallID = mo.Some("reused-id")
	call.Facts.ToolName = mo.Some("first")
	replay.Apply(&call)
	call.PromptNumber = 2
	call.Facts.ToolName = mo.Some("second")
	replay.Apply(&call)

	// Act by observing the first result after the second prompt's call, then its own result.
	result := call
	result.PromptNumber = 1
	result.Facts.OutputKind = mo.Some(execution.ToolResult)
	result.Facts.ToolName = mo.None[string]()
	result.Facts.Failed = mo.Some(true)
	replay.Apply(&result)
	result.PromptNumber = 2
	result.Facts.Failed = mo.Some(false)
	replay.Apply(&result)

	// Assert that each original row changed exactly once with no anonymous extra row.
	require.Equal(
		t,
		[]string{"×  first failed", "✓  second"},
		strings.Split(strings.TrimSpace(renderTestHistory(t, &replay, 55, false)), "\n"),
	)
}

// TestHistoryWrapsUnmatchedToolFailure keeps a failure body when the record has no matching start.
func TestHistoryWrapsUnmatchedToolFailure(t *testing.T) {
	t.Parallel()
	// Arrange a failure with a long first line and a distinct second line.
	var replay history
	var result execution.HistoryEvent
	result.Kind = execution.Output
	result.Facts.OutputKind = mo.Some(execution.ToolResult)
	result.Facts.Failed = mo.Some(true)
	result.Facts.Text = mo.Some("The native failure extends beyond this narrow pane. Tail.\nSecond line.")

	// Act by rendering the folded journal without a call to supply details.
	replay.Apply(&result)
	folded := renderTestHistory(t, &replay, 30, false)

	// Assert that the first line wraps and the second remains visible under the failure heading.
	require.Contains(t, folded, "×  Tool failed\n   The native failure")
	require.Contains(t, strings.ReplaceAll(folded, "\n   ", ""), "Tail.")
	require.Contains(t, folded, "\n   Second line.")
}

func testRenderTheme(t *testing.T) *theme.Theme {
	t.Helper()
	p, err := theme.Select(theme.Default)
	require.NoError(t, err)
	return p
}

func renderHistoryRows(t *testing.T, h *history, width int, expanded bool) []string {
	t.Helper()
	colors := testRenderTheme(t)
	var renderer *glamour.TermRenderer
	var rows []string
	entries := h.Entries()
	for i := range entries {
		item := &entries[i]
		if item.Hidden {
			continue
		}
		if renderer == nil && (item.Kind == viewdata.PromptEntry || item.Kind == viewdata.AnswerEntry) {
			renderer = colors.MakeMarkdown(width)
		}
		rows = append(rows, render.Entry(item, width, expanded, renderer, colors, h.SubagentRoles())...)
	}
	return rows
}

func visibleRows(rows []string) string {
	var plain strings.Builder
	for _, row := range rows {
		plain.WriteString(strings.TrimRight(theme.Clean(row), " "))
		plain.WriteByte('\n')
	}
	return plain.String()
}

func renderTestHistory(t *testing.T, h *history, width int, expanded bool) string {
	t.Helper()
	return visibleRows(renderHistoryRows(t, h, width, expanded))
}

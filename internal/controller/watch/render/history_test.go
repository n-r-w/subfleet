//go:build !integration

package render

import (
	"strings"
	"testing"
	"time"

	"charm.land/glamour/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// TestHistoryJoinsToolAndResult updates one tool entry without showing raw terminal instructions.
func TestHistoryJoinsToolAndResult(t *testing.T) {
	t.Parallel()
	// Arrange a committed call with multiline detail and a paired failed result with a terminal control.
	call := operator.HistoryEvent{
		Seq:          1,
		SessionId:    "sf-1",
		PromptNumber: 1,
		Kind:         operator.Output,
		CreatedAt:    time.Time{},
		Payload: operator.HistoryPayload{
			BackendSessionId: nil,
			Prompt:           nil,
			Kind:             new(operator.ToolCall),
			Text:             new("subject\nfull command"),
			Tool:             new("inspect"),
			ToolId:           new("call-1"),
			IsError:          nil,
			Outcome:          nil,
			Response:         nil,
			Failure:          nil,
			Detail:           nil,
			PaneScreen:       nil,
			HandlerId:        nil,
			InstalledVersion: nil,
			Subject:          nil,
			Args:             nil,
			Workflow:         nil,
		},
	}
	result := call
	result.Seq = 2
	result.Payload.Kind = new(operator.ToolResult)
	result.Payload.Tool = nil
	result.Payload.IsError = new(true)
	result.Payload.Text = new("failed!\x1b[2J")
	var replay history.History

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
	var replay history.History
	var call operator.HistoryEvent
	call.Kind = operator.Output
	call.Payload.Kind = new(operator.ToolCall)
	call.Payload.ToolId = new("id")
	call.Payload.Subject = new("draft")
	call.Payload.Args = map[string]any{"query": "draft"}
	result := call
	result.Payload.Kind = new(operator.ToolResult)
	result.Payload.Subject = new("final")
	result.Payload.Args = map[string]any{"query": "final", "scope": "all"}
	result.Payload.Text = new("found")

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
	var replay history.History
	var call operator.HistoryEvent
	call.Kind = operator.Output
	call.PromptNumber = 1
	call.Payload.Kind = new(operator.ToolCall)
	call.Payload.ToolId = new("reused-id")
	call.Payload.Tool = new("first")
	replay.Apply(&call)
	call.PromptNumber = 2
	call.Payload.Tool = new("second")
	replay.Apply(&call)

	// Act by observing the first result after the second prompt's call, then its own result.
	result := call
	result.PromptNumber = 1
	result.Payload.Kind = new(operator.ToolResult)
	result.Payload.Tool = nil
	result.Payload.IsError = new(true)
	replay.Apply(&result)
	result.PromptNumber = 2
	result.Payload.IsError = new(false)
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
	var replay history.History
	var result operator.HistoryEvent
	result.Kind = operator.Output
	result.Payload.Kind = new(operator.ToolResult)
	result.Payload.IsError = new(true)
	result.Payload.Text = new("The native failure extends beyond this narrow pane. Tail.\nSecond line.")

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

func renderHistoryRows(t *testing.T, h *history.History, width int, expanded bool) []string {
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
		if renderer == nil && (item.Kind == history.PromptEntry || item.Kind == history.AnswerEntry) {
			renderer = colors.MakeMarkdown(width)
		}
		rows = append(rows, Entry(item, width, expanded, renderer, colors, h.SubagentRoles())...)
	}
	return rows
}

func visibleRows(rows []string) string {
	var plain strings.Builder
	for _, row := range rows {
		plain.WriteString(strings.TrimRight(ansi.Strip(row), " "))
		plain.WriteByte('\n')
	}
	return plain.String()
}

func renderTestHistory(t *testing.T, h *history.History, width int, expanded bool) string {
	t.Helper()
	return visibleRows(renderHistoryRows(t, h, width, expanded))
}

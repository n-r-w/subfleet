//go:build !integration

package render

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestRenderToolEntrySanitizesANSIAndExpandsArgs verifies tool folding, expansion, and terminal escape stripping.
func TestRenderToolEntrySanitizesANSIAndExpandsArgs(t *testing.T) {
	t.Parallel()
	// Arrange a failed tool entry carrying multiline detail, structured arguments, and a terminal clear sequence.
	colors := testRenderTheme(t)
	entry := viewdata.Entry{
		Kind:         viewdata.ToolEntry,
		Title:        "×  inspect failed",
		WorkflowCall: mo.None[viewdata.WorkflowCall](),
		Settlement:   "",
		Detail:       "subject\nfull command",
		Result:       "failed!\x1b[2J",
		Args: []viewdata.ToolArgument{
			{Key: "query", Value: "final"},
			{Key: "scope", Value: "all"},
		},
		Workflow: mo.None[viewdata.WorkflowEvent](),
		Subagent: mo.None[viewdata.SubagentCall](),
		Hidden:   false,
		Status:   viewdata.StatusFailure,
	}

	// Act by rendering folded and expanded rows.
	foldedRows := Entry(&entry, 55, false, nil, colors, nil)
	folded := visibleRows(foldedRows)
	expanded := visibleRows(Entry(&entry, 55, true, nil, colors, nil))

	// Assert ANSI clear sequence is stripped while folded/expanded layouts show the expected details.
	for _, row := range foldedRows {
		require.NotContains(t, row, "\x1b[2J")
	}
	require.Contains(t, folded, "×  inspect failed")
	require.Contains(t, folded, "subject")
	require.Contains(t, folded, "failed!")
	require.NotContains(t, folded, "full command")
	require.Contains(t, expanded, "query: final")
	require.Contains(t, expanded, "scope: all")
	require.Contains(t, expanded, "failed!")
}

// TestRenderWorkflowAndSubagentEntries verifies viewdata-driven workflow and subagent card formatting.
func TestRenderWorkflowAndSubagentEntries(t *testing.T) {
	t.Parallel()
	// Arrange one workflow transition entry and one subagent_send entry with role enrichment.
	colors := testRenderTheme(t)
	ts := time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC)
	wfEntry := viewdata.Entry{
		Kind:         viewdata.WorkflowEntry,
		Title:        "",
		Settlement:   "",
		Detail:       "",
		Result:       "",
		Args:         nil,
		WorkflowCall: mo.None[viewdata.WorkflowCall](),
		Workflow: mo.Some(viewdata.WorkflowEvent{
			RunID:      "run-1",
			WorkflowID: "review",
			Revision:   2,
			Kind:       viewdata.WorkflowTransition,
			From: mo.Some(viewdata.WorkflowStage{
				ID:      "plan",
				Summary: "Plan",
			}),
			To: mo.Some(viewdata.WorkflowStage{
				ID:      "done",
				Summary: "Done",
			}),
			Ground:              mo.Some("verified"),
			Basis:               mo.Some("Checks passed"),
			Reason:              mo.None[string](),
			SuccessorID:         mo.None[string](),
			SuccessorWorkflowID: mo.None[string](),
			SuccessorStage:      mo.None[viewdata.WorkflowStage](),
			CreatedAt:           ts,
		}),
		Subagent: mo.None[viewdata.SubagentCall](),
		Hidden:   false,
		Status:   viewdata.StatusInfo,
	}
	subEntry := viewdata.Entry{
		Kind:         viewdata.SubagentEntry,
		Title:        "",
		Settlement:   "",
		Detail:       "",
		Result:       "",
		Args:         nil,
		WorkflowCall: mo.None[viewdata.WorkflowCall](),
		Workflow:     mo.None[viewdata.WorkflowEvent](),
		Subagent: mo.Some(viewdata.SubagentCall{
			Op:                     viewdata.SubagentOpSend,
			State:                  viewdata.SubagentSucceeded,
			Subagent:               "",
			SessionID:              "sf-1",
			SessionIDs:             nil,
			Description:            "",
			CWD:                    "",
			Prompt:                 "",
			Message:                "First line\nSecond line",
			TimeoutSeconds:         mo.None[float64](),
			RawResult:              "{}",
			ErrorText:              "",
			InitSubagents:          nil,
			InitWorkflows:          nil,
			ListParsed:             false,
			ListItems:              nil,
			StartedID:              "",
			WaitParsed:             false,
			WaitTimeout:            false,
			WaitResults:            nil,
			WaitInactiveSessionIDs: nil,
			StatusParsed:           false,
			Sessions:               nil,
			StopOutcome:            "",
		}),
		Hidden: false,
		Status: viewdata.StatusSuccess,
	}
	roles := map[string]string{"sf-1": "extractor"}

	// Act by rendering both entries collapsed and expanded.
	wfCollapsed := visibleRows(Entry(&wfEntry, 100, false, nil, colors, roles))
	wfExpanded := visibleRows(Entry(&wfEntry, 100, true, nil, colors, roles))
	subCollapsed := visibleRows(Entry(&subEntry, 100, false, nil, colors, roles))
	subExpanded := visibleRows(Entry(&subEntry, 100, true, nil, colors, roles))

	// Assert collapsed omits verbose rationale/second lines while expanded reveals them.
	require.Contains(t, wfCollapsed, "workflow_transition · review")
	require.NotContains(t, wfCollapsed, "Basis:")
	require.Contains(t, wfExpanded, "Basis: Checks passed")
	// Assert both presentations distinguish inferred native calls from recorded workflow events.
	require.NotContains(t, wfCollapsed, "Unverified")
	require.Contains(t, subCollapsed, "Unverified")
	require.Contains(t, subExpanded, "Unverified")
	require.Contains(t, subCollapsed, "◆  subagent_send · sf-1 (extractor)")
	require.Contains(t, subCollapsed, "First line")
	require.NotContains(t, subCollapsed, "Second line")
	require.Contains(t, subExpanded, "Second line")
}

// testRenderTheme returns the default monitor theme for render package tests.
func testRenderTheme(t *testing.T) *theme.Theme {
	t.Helper()
	p, err := theme.Select(theme.Default)
	require.NoError(t, err)
	return p
}

// visibleRows strips ANSI sequences and trailing spaces so assertions compare visible lines.
func visibleRows(rows []string) string {
	var plain strings.Builder
	for _, row := range rows {
		plain.WriteString(strings.TrimRight(ansi.Strip(row), " "))
		plain.WriteByte('\n')
	}
	return plain.String()
}

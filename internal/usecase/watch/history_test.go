//go:build !integration

package watch

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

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

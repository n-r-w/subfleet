//go:build !integration

package history

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestHistoryRevisionsAndTokenRedaction checks incremental vs reflow revisions, raw workflow storage, and sanitization.
func TestHistoryRevisionsAndTokenRedaction(t *testing.T) {
	t.Parallel()
	// Arrange a history and append a prompt followed by a workflow MCP tool call carrying an orchestrator token.
	var h History
	require.Equal(t, uint64(0), h.Revision())
	require.Equal(t, uint64(0), h.ReflowRevision())

	applyHistoryRecord(&h, 1, operator.TurnAccepted, new("hello\x1b[31m\t\r\nworld"))
	revAfterPrompt := h.Revision()
	require.Equal(t, uint64(1), revAfterPrompt)
	require.Equal(t, uint64(0), h.ReflowRevision())
	require.Equal(t, "hello    \nworld", h.Entries()[0].Detail)

	var call operator.HistoryEvent
	call.Kind, call.PromptNumber = operator.Output, 1
	call.Payload.Kind = new(operator.ToolCall)
	call.Payload.Tool = new("mcp_subfleet_workflow_transition")
	call.Payload.ToolId = new("t-1")
	call.Payload.Args = map[string]any{
		"orchestrator_token": "sfo_secret",
		"to":                 "verify",
		"nested":             map[string]any{"orchestrator_token": "sfo_nested", "keep": "yes"},
	}
	h.Apply(&call)
	require.Greater(t, h.Revision(), revAfterPrompt)
	require.Equal(t, uint64(0), h.ReflowRevision())
	toolEntry := h.Entries()[1]
	require.Equal(t, ToolEntry, toolEntry.Kind)
	require.Equal(t, StatusInfo, toolEntry.Status)
	for _, arg := range toolEntry.Args {
		require.NotEqual(t, "orchestrator_token", arg.Key)
		require.NotContains(t, arg.Value, "sfo_secret")
		require.NotContains(t, arg.Value, "sfo_nested")
	}

	// Act by applying the matching workflow event, which suppresses the raw tool call in place.
	var wf operator.HistoryEvent
	wf.Kind, wf.PromptNumber = operator.Workflow, 1
	wf.Payload.Workflow = &operator.WorkflowEvent{
		RunId:               "run-1",
		WorkflowId:          "coding",
		Revision:            2,
		Kind:                operator.Transition,
		From:                nil,
		To:                  nil,
		Ground:              nil,
		Basis:               nil,
		Reason:              nil,
		SuccessorId:         nil,
		SuccessorWorkflowId: nil,
		SuccessorStage:      nil,
		CreatedAt:           wf.CreatedAt,
	}
	h.Apply(&wf)

	// Assert reflowRevision incremented, the raw tool call is hidden, and raw WorkflowEvent is stored without heading.
	require.Positive(t, h.ReflowRevision())
	require.True(t, h.Entries()[1].Hidden)
	wfEntry := h.Entries()[2]
	require.Equal(t, WorkflowEntry, wfEntry.Kind)
	require.Empty(t, wfEntry.Title)
	require.NotNil(t, wfEntry.Workflow)
	require.Equal(t, "coding", wfEntry.Workflow.WorkflowId)
}

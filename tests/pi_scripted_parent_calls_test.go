//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
)

// TestScriptedPiParentCalls checks parent Stop and unread Send after the previous observation was canceled.
func TestScriptedPiParentCalls(t *testing.T) {
	t.Parallel()
	// Arrange three children and a terminal parent error that cancels observation but leaves delegated work running.
	h, peer, task := startScriptedPi(t, false, false)
	path := "/api/v1/web/tasks/" + task
	const stream = "task"
	openScriptedPiStream(t, h, stream, task, "")
	ready := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
	})
	require.Nil(t, ready.Chat.Error)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "start-children", "text": "Delegate before a parent failure"})
	model := nextScriptCall(t, peer, pi.ModelPath)
	children := make([]pi.ScriptCall, 0, 3)
	for _, id := range []string{"complete-before-stop", "complete-before-send", "still-running-at-stop"} {
		model.Reply(scriptedReply(scriptedStart(id, "worker", "managed", h.dir)))
		children = append(children, nextScriptCall(t, peer, pi.ChildPath))
		model = nextScriptCall(t, peer, pi.ModelPath)
	}
	model.Reply(map[string]any{"error": "400 Bad Request"})
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "failed"
	})

	// Act by completing the first child before the parent's next Stop, leaving an unread answer.
	const completed, unread = "answer-before-parent-stop", "answer-before-rejected-send"
	children[0].Reply(scriptedReply(scriptedText(completed)))
	awaitScriptedChildSettlement(t, h, stream, path, children[0].Session)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "recover-parent", "text": "Recover existing delegated work"})
	model = nextScriptCall(t, peer, pi.ModelPath)
	require.NotContains(t, string(model.Input), completed)
	model.Reply(scriptedReply(scriptedStop("stop-completed", children[0].Session)))
	model = nextDeliveryModel(t, h, peer, path)
	// Assert the parent Stop preserved the completed outcome and the result remains due once.
	require.Equal(t, "completed", scriptedMCPField(t, model.Input, "stop-completed", "outcome"))

	// Act by completing the second child after the model starts preparing the next operation but before Send is called.
	children[1].Reply(scriptedReply(scriptedText(unread)))
	awaitScriptedChildSettlement(t, h, stream, path, children[1].Session)
	model.Reply(scriptedReply(scriptedTool("send-unread", "mcp__subfleet__subagent_send", map[string]any{
		"orchestrator_token": "managed", "session_id": children[1].Session, "message": "Must not start a new task",
	})))
	model = nextDeliveryModel(t, h, peer, path)
	// Assert Send was rejected; only the earlier answer is due and the model never asks to resend.
	require.NotEmpty(t, scriptedMCPField(t, model.Input, "send-unread", "error"))
	require.NotContains(t, string(model.Input), `"disposition"`)

	// Act by stopping only the last running child, now with no observation in this request.
	model.Reply(scriptedReply(scriptedStop("stop-running", children[2].Session)))
	model = nextDeliveryModel(t, h, peer, path)
	require.Equal(t, "stopped", scriptedMCPField(t, model.Input, "stop-running", "outcome"))
	require.NotContains(t, string(model.Input), "Subagent "+children[2].Session+": stopped")
	model.Reply(scriptedReply(scriptedText("Checked all three sessions")))

	// Assert both saved answers were claimed exactly once. The stopped child was consumed by Stop, not by a new wait.
	end := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "completed"
	})
	for _, marker := range []string{completed, unread} {
		require.Equal(t, 1, strings.Count(string(model.Input), marker))
	}
	require.Len(t, end.Sessions, 3)
	db, closeDB, err := h.daemon.AcquireSQLDB(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, closeDB()) }()
	const waits = `SELECT count(*) FROM managed_calls c JOIN call_targets t ON t.call_id=c.id
		WHERE c.attempt_id=? AND c.tool='automatic_wait' AND t.local_id=?`
	for i, child := range children {
		var reads int
		require.NoError(t, db.QueryRowContext(t.Context(), waits, end.Chat.AttemptId, child.Session).Scan(&reads))
		if i == 2 {
			require.Zero(t, reads)
		} else {
			require.Equal(t, 1, reads)
		}
	}
	select {
	case call := <-peer.ChildCalls:
		t.Fatalf("unexpected new delegated provider call for %s", call.Session)
	default:
	}
}

// awaitScriptedChildSettlement observes committed completion without claiming the answer.
func awaitScriptedChildSettlement(t *testing.T, h *runtimeCase, stream, path, id string) {
	t.Helper()
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		for _, session := range view.Sessions {
			if session.Id == id && session.Outcome != nil && string(*session.Outcome) == "completed" {
				return true
			}
		}
		return false
	})
}

// scriptedStop builds a parent MCP Stop, distinct from Operator Stop.
func scriptedStop(id, session string) map[string]any {
	return scriptedTool(id, "mcp__subfleet__subagent_stop", map[string]any{
		"orchestrator_token": "managed", "session_id": session,
	})
}

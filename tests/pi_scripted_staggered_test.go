//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
)

// TestScriptedPiStaggered delivers two outcomes before a slower sibling and then attributes a user stop.
func TestScriptedPiStaggered(t *testing.T) {
	t.Parallel()
	// Arrange three real delegated Pi turns that wait for separate model responses.
	h, peer, path, ready := startScriptedPi(t, false, false)
	const stream = scriptedTaskStream
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "staggered", "text": "Delegate three subtasks"})
	model := nextScriptCall(t, peer, pi.ModelPath)
	children := make([]pi.ScriptCall, 0, 3)
	for _, id := range []string{"fast", "failure", "slow"} {
		model.Reply(scriptedReply(scriptedStart(id, "worker", "managed", h.dir)))
		children = append(children, nextScriptCall(t, peer, pi.ChildPath))
		model = nextScriptCall(t, peer, pi.ModelPath)
	}

	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Task.Background != nil && view.Task.Background.Subagents == 3
	})

	// Act by steering the first child's already-running inference through the parent tool.
	const runningSteer = "delegated-running-steer"
	model.Reply(scriptedReply(scriptedTool("steer-worker", "mcp__subfleet__subagent_send", map[string]any{
		"orchestrator_token": "managed", "session_id": children[0].Session, "message": runningSteer,
	})))
	allowScriptedSteer(t, peer, runningSteer)
	children[0].Reply(scriptedReply(scriptedText("Partial work before delegated Steer")))
	revised := nextScriptCall(t, peer, pi.ChildPath)
	// Assert Steer keeps the original session and does not add another outstanding outcome.
	require.Equal(t, children[0].Session, revised.Session)
	require.Contains(t, string(revised.Input), runningSteer)
	model = nextDeliveryModel(t, h, peer, path)
	stillWorking := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, 200, nil)
	require.EqualValues(t, 3, stillWorking.Task.Background.Subagents)

	// Act by completing two children before crossing the next model input boundary.
	const fastAnswer, failedAnswer = "staggered-success-marker", "400 Bad Request: staggered-failure-marker"
	revised.Reply(scriptedReply(scriptedText(fastAnswer)))
	children[1].Reply(map[string]any{"error": failedAnswer})
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Task.Background != nil && view.Task.Background.Subagents == 1
	})
	model.Reply(scriptedReply(scriptedText("Independent work finished")))
	model = nextDeliveryModel(t, h, peer, path)
	// Assert the available outcomes reach Pi without waiting for the slow session.
	require.Contains(t, string(model.Input), fastAnswer)
	require.NotContains(t, string(model.Input), "Partial work before delegated Steer")
	failures := scriptedResultMessages(t, model.Input, children[1].Session)
	require.Len(t, failures, 1)
	require.Contains(t, failures[0], "failed")
	// Act by reusing the completed session after its original answer has been delivered.
	model.Reply(scriptedReply(scriptedTool("reuse", "mcp__subfleet__subagent_send", map[string]any{
		"orchestrator_token": "managed", "session_id": children[0].Session, "message": "Reused session follow-up",
	})))
	reused := nextScriptCall(t, peer, pi.ChildPath)
	// Assert the follow-up starts on the same delegated session.
	require.Equal(t, children[0].Session, reused.Session)
	require.Contains(t, string(reused.Input), "Reused session follow-up")
	nextScriptCall(t, peer, pi.ModelPath).Reply(scriptedReply(scriptedText("Handled success and failure")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Task.Waiting && view.Task.Background != nil && view.Task.Background.Subagents == 2
	})
	// Act by completing the reused session, then acknowledge its new answer.
	const followupAnswer = "staggered-follow-up-marker"
	reused.Reply(scriptedReply(scriptedText(followupAnswer)))
	model = nextDeliveryModel(t, h, peer, path)
	require.Contains(t, string(model.Input), followupAnswer)
	model.Reply(scriptedReply(scriptedText("Handled the reused session answer")))
	waiting := awaitScriptedPiTask(
		t,
		h,
		stream,
		path,
		func(view operator.WebTaskResponse) bool { return view.Task.Waiting },
	)
	// Assert only the slow sibling is still outstanding.
	require.EqualValues(t, 1, waiting.Task.Background.Subagents)

	// Act by stopping only the slow session from Workbench.
	slow := children[2].Session
	scope := scriptedHTTP[operator.WebStopScope](t, h, http.MethodGet,
		path+"/stop-scope?session_id="+url.QueryEscape(slow), 200, nil)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, "/api/v1/web/stops", 202, map[string]any{
		"operation_id": "user-stop", "task_id": ready.Task.Id, "session_id": slow, "scope_token": scope.ScopeToken,
	})
	// Assert the root received an attributed stop, not an automatic retry.
	model = nextDeliveryModel(t, h, peer, path)
	stops := scriptedResultMessages(t, model.Input, slow)
	require.Len(t, stops, 1)
	require.Contains(t, stops[0], "stopped")
	require.Contains(t, stops[0], "user")
	model.Reply(scriptedReply(scriptedText("Acknowledged the user stop")))
	settled := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "completed"
	})
	require.Len(t, settled.Sessions, 3)
	// The only delivered answers for this session belong to the steered task and the explicit follow-up.
	db, closeDB, err := h.daemon.AcquireSQLDB(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, closeDB()) }()
	const query = `SELECT count(*) FROM call_targets t JOIN managed_calls c ON c.id=t.call_id
		WHERE c.tool='automatic_wait' AND t.local_id=? AND t.outcome='completed'`
	var answers int
	require.NoError(t, db.QueryRowContext(t.Context(), query, revised.Session).Scan(&answers))
	require.Equal(t, 2, answers)
	// Timeout renewal and a silent recheck are allowed; steering must not start a parallel wait.
	const overlap = `WITH reads AS (
		SELECT min(a.cursor) AS started, max(a.cursor) AS returned FROM call_targets t
		JOIN managed_calls c ON c.id=t.call_id JOIN session_activity a ON a.call_id=c.id
		WHERE c.tool='automatic_wait' AND t.local_id=? GROUP BY c.id)
		SELECT count(*) FROM reads first JOIN reads second ON second.started BETWEEN first.started+1 AND first.returned`
	var concurrentReads int
	require.NoError(t, db.QueryRowContext(t.Context(), overlap, revised.Session).Scan(&concurrentReads))
	require.Zero(t, concurrentReads)
	select {
	case call := <-peer.ChildCalls:
		t.Fatalf("unexpected retry of delegated session %s", call.Session)
	default:
	}
}

// allowScriptedSteer releases the native input hook and waits until Pi has actually queued the Steer.
func allowScriptedSteer(t *testing.T, peer pi.Scripted, text string) {
	t.Helper()
	input := nextScriptCall(t, peer, pi.InputPath)
	require.JSONEq(t, `"`+text+`"`, string(input.Input))
	input.Reply(nil)
	assertScriptedSteerQueued(t, peer, text)
}

// assertScriptedSteerQueued observes the native queue before a gated model answer can consume it.
func assertScriptedSteerQueued(t *testing.T, peer pi.Scripted, text string) {
	t.Helper()
	queued := nextScriptCall(t, peer, pi.QueuedPath)
	require.JSONEq(t, `{"text":"`+text+`","pending":true}`, string(queued.Input))
	queued.Reply(nil)
}

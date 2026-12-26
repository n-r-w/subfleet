//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// TestScriptedPiRecovery verifies native provider retry keeps a command and terminal failure cancels one.
func TestScriptedPiRecovery(t *testing.T) {
	t.Parallel()
	// Arrange a real Pi with native retry enabled and a test-controlled shell.
	h, peer, task := startScriptedPi(t, true, false)
	path := "/api/v1/web/tasks/" + task
	const stream = "task"
	openScriptedPiStream(t, h, stream, task, "")
	ready := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
	})
	require.Nil(t, ready.Chat.Error)

	// Act by failing one inference recoverably while a shell is running.
	command, model := startRecoveryCommand(t, h, peer, path, "retry")
	model.Reply(map[string]any{"error": "503 Service Unavailable"})
	retried := nextDeliveryModel(t, h, peer, path)
	select {
	case <-command.Canceled:
		t.Fatal("retry canceled the running command")
	default:
	}
	retried.Reply(scriptedReply(scriptedText("Recovered")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool { return view.Task.Waiting })
	command.Reply(map[string]any{"output": "result-after-retry", "code": 0})
	model = nextDeliveryModel(t, h, peer, path)
	require.Contains(t, string(model.Input), "result-after-retry")
	model.Reply(scriptedReply(scriptedText("Recovered result used")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.CanSend && view.Chat.Outcome != nil
	})

	// Act again, this time with a terminal provider failure while a different shell is running.
	command, model = startRecoveryCommand(t, h, peer, path, "terminal")
	model.Reply(map[string]any{"error": "400 Bad Request"})
	select {
	case <-command.Canceled:
	case <-time.After(harness.Timeout):
		t.Fatal("terminal model failure did not cancel the command")
	}
	// Assert the failure is visible, the launch stays unsettled, and no work carries to a new request.
	failed := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "failed"
	})
	require.Nil(t, failed.Task.Background)
	require.False(t, failed.Task.Waiting)
	require.NotEmpty(t, failed.Chat.Error)
	require.Len(t, scriptedBashRows(failed, "tool_result", false), 1)
	launches := scriptedBashRows(failed, "tool_call", true)
	require.Len(t, launches, 2)
	require.Equal(t, *failed.Chat.AttemptId, launches[1].Chat.AttemptId)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": "recover-again", "text": "Fresh work after failure"})
	model = nextDeliveryModel(t, h, peer, path)
	require.Contains(t, string(model.Input), "Fresh work after failure")
	model.Reply(scriptedReply(scriptedText("Fresh answer")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "completed"
	})
}

// startRecoveryCommand starts one request, then waits for both the shell and next inference.
func startRecoveryCommand(
	t *testing.T,
	h *runtimeCase,
	peer pi.Scripted,
	path, operation string,
) (pi.ScriptCall, pi.ScriptCall) {
	t.Helper()
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
		map[string]any{"operation_id": operation, "text": "Run a background command: " + operation})
	nextScriptCall(t, peer, pi.ModelPath).Reply(scriptedReply(scriptedTool(operation, "bash", map[string]any{
		"command": peer.Command, "background": true,
	})))
	return nextScriptCall(t, peer, pi.ShellPath), nextScriptCall(t, peer, pi.ModelPath)
}

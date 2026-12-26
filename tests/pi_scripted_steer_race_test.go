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

// assertScriptedSteerRace lets a command result overtake a parked Steer while Pi is accepting the input.
func assertScriptedSteerRace(
	t *testing.T,
	h *runtimeCase,
	peer pi.Scripted,
	path, stream string,
	parked operator.WebTaskResponse,
	child, command pi.ScriptCall,
) {
	t.Helper()
	const instruction, output = "parked-racing-steer", "command-finished-during-steer"
	// Act by holding the native Steer handler before enqueueing, then releasing the command.
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202, map[string]any{
		"operation_id": "racing-steer", "text": instruction, "steer_attempt": parked.Chat.AttemptId,
		"epoch": parked.Chat.Epoch, "capability_revision": parked.Chat.Controls.CapabilityRevision,
	})
	input := nextScriptCall(t, peer, pi.InputPath)
	require.JSONEq(t, `"`+instruction+`"`, string(input.Input))
	command.Reply(map[string]any{"output": output, "code": 0})
	first := nextDeliveryModel(t, h, peer, path)
	require.Contains(t, string(first.Input), output)
	require.NotContains(t, string(first.Input), instruction)

	// Act by admitting Steer while inference on the result is in flight.
	input.Reply(nil)
	assertScriptedSteerQueued(t, peer, instruction)
	first.Reply(scriptedReply(scriptedText("Saw the command outcome")))
	steered := nextDeliveryModel(t, h, peer, path)
	// Assert the next input has one Steer and one retained command result, not a replay.
	require.Equal(t, 1, strings.Count(string(steered.Input), instruction))
	require.Equal(t, 1, strings.Count(string(steered.Input), output))
	steered.Reply(scriptedReply(scriptedText("Handled the concurrent instruction")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Task.Waiting && view.Task.Background != nil && view.Task.Background.Subagents == 1
	})

	// Act by releasing the other pending source and assert the request settles without another attempt.
	const answer = "child-after-racing-steer"
	child.Reply(scriptedReply(scriptedText(answer)))
	last := nextDeliveryModel(t, h, peer, path)
	require.Equal(t, 1, strings.Count(string(last.Input), answer))
	require.Equal(t, 1, strings.Count(string(last.Input), output))
	last.Reply(scriptedReply(scriptedText("Used the two results and the instruction")))
	settled := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "completed"
	})
	require.Equal(t, parked.Chat.AttemptId, settled.Chat.AttemptId)
	require.Nil(t, settled.Task.Background)
}

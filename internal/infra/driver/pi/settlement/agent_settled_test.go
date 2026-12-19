//go:build !integration

package settlement

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
)

// TestToolResultContent distinguishes plain text from structured data and absent results.
func TestToolResultContent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fields, want string
	}{
		{"bodyless", "", ""},
		{"empty", `,"content":[]`, ""},
		{"text", `,"content":[{"type":"text","text":" one "},{"type":"text","text":"two"}]`, " one \ntwo"},
		{
			"annotated", `,"content":[{"type":"text","text":"ok","extra":false}]`,
			`{"content":[{"type":"text","text":"ok","extra":false}]}`,
		},
		{"details", `,"details":{"exitCode":0}`, `{"details":{"exitCode":0}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an executed tool with a numeric call ID.
			var turn Observation
			record := finalMessage(`{"role":"toolResult","toolCallId":17` + tc.fields + "}")

			// Act on its final message.
			progress := turn.Observe(record)

			// Assert the result belongs to that call, not the turn answer.
			require.Len(t, progress, 1)
			require.Equal(t, execution.ToolResult, progress[0].Kind)
			require.Equal(t, "17", progress[0].ToolID)
			require.Equal(t, tc.want, progress[0].Text)
			require.Empty(t, turn.Settle(nil).Settlement.Response)
		})
	}
}

// TestObservationDiscardsFailedAttemptText checks recovery and ordered block normalization.
func TestObservationDiscardsFailedAttemptText(t *testing.T) {
	t.Parallel()
	// Arrange an assistant failure with partial output and a later successful tool use.
	var turn Observation
	failed := finalMessage(`{"role":"assistant","stopReason":"error","errorMessage":"original failure\nmore",` +
		`"content":[{"type":"text","text":"partial"}]}`)
	recovered := finalMessage(`{"role":"assistant","stopReason":"toolUse",` +
		`"content":[{"type":"thinking","thinking":"progress"},{"type":"toolCall","id":"call","name":"read"}]}`)

	// Act on the failed attempt and assert its original diagnostic.
	turn.Observe(failed)
	require.EqualError(t, turn.failure, "original failure\nmore")

	// Act on the later successful attempt.
	progress := turn.Observe(recovered)
	// Assert old text does not survive recovery and block order is retained.
	require.NoError(t, turn.failure)
	require.Empty(t, turn.text)
	require.Len(t, progress, 2)
	require.Equal(t, execution.Thinking, progress[0].Kind)
	require.Equal(t, execution.ToolCall, progress[1].Kind)
}

// finalMessage wraps an assistant or tool result in Pi's final message event.
func finalMessage(body string) framing.Envelope {
	return framing.Envelope{
		Type:          "message_end",
		ID:            "",
		Aborted:       nil,
		ExtensionPath: "",
		Event:         "",
		Error:         "",
		Steering:      nil,
		FollowUp:      nil,
		Message:       jsontext.Value(body),
		Method:        "",
		NotifyType:    "",
		Update:        framing.AssistantUpdate{},
		ToolCallID:    "",
		ToolName:      "",
		Result:        nil,
		PartialResult: nil,
		IsError:       false,
	}
}

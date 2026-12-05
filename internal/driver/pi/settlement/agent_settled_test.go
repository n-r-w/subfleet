//go:build !integration

package settlement

import (
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestObservationDiscardsFailedAttemptText checks recovery and ordered block normalization.
func TestObservationDiscardsFailedAttemptText(t *testing.T) {
	t.Parallel()
	// Arrange an assistant failure with partial output and a later successful tool use.
	var turn Observation
	failed := message{
		Role:         roleAssistant,
		StopReason:   reasonError,
		ErrorMessage: "original failure\nmore",
		Content:      []block{{Type: blockText, Text: "partial", Thinking: "", ID: "", Name: "", Arguments: nil}},
		ToolCallID:   nil,
		IsError:      false,
	}
	recovered := message{
		Role:         roleAssistant,
		StopReason:   reasonToolUse,
		ErrorMessage: "",
		Content: []block{
			{Type: blockThinking, Text: "", Thinking: "progress", ID: "", Name: "", Arguments: nil},
			{Type: blockToolCall, Text: "", Thinking: "", ID: "call", Name: "read", Arguments: nil},
		},
		ToolCallID: nil,
		IsError:    false,
	}
	// Act on each final message.
	turn.observeMessage(failed)
	require.EqualError(t, turn.failure, "original failure\nmore")
	progress := turn.observeMessage(recovered)
	// Assert old text does not survive recovery and block order is retained.
	require.NoError(t, turn.failure)
	require.Empty(t, turn.text)
	require.Len(t, progress, 2)
	require.Equal(t, state.Thinking, progress[0].Kind)
	require.Equal(t, state.ToolCall, progress[1].Kind)
}

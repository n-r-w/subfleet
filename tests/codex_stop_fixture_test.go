//go:build integration

package tests

import (
	"bufio"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// codexSteerAck signals that the driver consumed the steer acknowledgment without delivery.
const codexSteerAck = "codex-steer-acked"

// codexGateSteer round-trips the next frame before releasing the independent stop request.
func codexGateSteer(t *testing.T, scanner *bufio.Scanner) {
	t.Helper()
	// The reader handles this approval after consuming the preceding steer reply; no user item has been sent yet.
	codexApproval(t, scanner)
	require.NoError(t, os.WriteFile(codexSteerAck, nil, 0o600))
}

// codexStopPendingDelivery answers only after receiving the interrupt on the known native turn.
func codexStopPendingDelivery(t *testing.T, thread, turn, scenario string, id any) {
	t.Helper()
	switch scenario {
	case "natural-pending-delivery":
		codexStopCrossing(t, thread, turn, "inactive-before-terminal", id)
	case "fault-pending-delivery":
		codexStopCrossing(t, thread, turn, "independent-refusal", id)
	default:
		codexFrame(t, map[string]any{"id": id, "result": map[string]any{}})
		codexTerminal(t, thread, turn, "interrupted", "")
	}
}

// codexInterruptedError supplies the primary error only in the terminal notification.
func codexInterruptedError(t *testing.T, thread, id string) {
	t.Helper()
	codexFrame(t, map[string]any{"method": "turn/completed", "params": map[string]any{
		"threadId": thread,
		"turn": map[string]any{
			"id": id, "status": "interrupted", "itemsView": "notLoaded", "items": []any{},
			"error": map[string]any{
				"message":           " interrupted by backend!\nsecond line. ",
				"additionalDetails": " details. \n",
				"codexErrorInfo":    "tooManyDenials",
				"misalignment": map[string]any{
					"errorType": "optional review", "detailedExplanation": "excluded explanation",
					"steer": "excluded continuation", "reviewTarget": "excluded target",
				},
			},
		},
	}})
}

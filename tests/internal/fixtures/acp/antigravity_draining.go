//go:build integration

package acp

import (
	"encoding/json/jsontext"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Drain prompts and the FIFO let the test choose native response order independently of HTTP admissions.
const (
	agyDrainPrompt         = "hold dual response"
	agyDrainGate           = "managed-acp-drain"
	agyOriginalFirst       = "original first"
	agyFollowUpSteer       = "follow up after handover"
	agyCorrectionRefused   = "refuse correction first"
	agyCorrectionAmbiguous = "ambiguous correction first"
	agyCorrectionClean     = "acknowledge correction first"
	agyFinishOriginal      = "finish original"
)

// drainPrompt scripts one original prompt and concurrent corrections with controlled response ordering.
func (w *agyWorkbench) drainPrompt(t *testing.T, send func(any), id jsontext.Value, text string) bool {
	t.Helper()
	if text == agyDrainPrompt {
		require.Empty(t, w.active)
		if w.drain == nil {
			require.NoError(t, unix.Mkfifo(agyDrainGate, 0o600))
			gate, err := os.OpenFile(agyDrainGate, os.O_RDWR, 0)
			require.NoError(t, err)
			w.drain = gate
			t.Cleanup(func() { require.NoError(t, gate.Close()) })
		}
		w.active = id.Clone()
		sendAgyChunk(send, agySessionID, agyAssistantChunk, "original")
		return true
	}
	if w.drain == nil || len(w.active) == 0 {
		return false
	}
	switch text {
	case agyOriginalFirst:
		awaitDrainPhase(t, w.drain, 'o')
		sendEndTurn(send, w.active, submission.StopReasonEndTurn)
		w.active = id.Clone()
		sendAgyChunk(send, agySessionID, agyAssistantChunk, " after handover")
	case agyFollowUpSteer:
		awaitDrainPhase(t, w.drain, 'd')
		sendEndTurn(send, w.active, submission.StopReasonEndTurn)
		w.active = nil
		sendEndTurn(send, id, submission.StopReasonEndTurn)
	case agyCorrectionRefused:
		send(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "correction refused"}})
	case agyCorrectionAmbiguous:
		send(map[string]any{"id": id, "error": map[string]any{"code": -32603, "message": "ambiguous correction fault"}})
	case agyCorrectionClean:
		sendEndTurn(send, id, submission.StopReasonEndTurn)
	case agyFinishOriginal:
		sendAgyChunk(send, agySessionID, agyAssistantChunk, " completed")
		sendEndTurn(send, id, submission.StopReasonEndTurn)
		sendEndTurn(send, w.active, submission.StopReasonEndTurn)
		w.active = nil
	default:
		t.Fatalf("unexpected correction on the held ACP reply: %q", text)
	}
	return true
}

// awaitDrainPhase bounds how long the peer waits for the scenario to release a response.
func awaitDrainPhase(t *testing.T, gate *os.File, want byte) {
	t.Helper()
	require.NoError(t, gate.SetReadDeadline(time.Now().Add(harness.Timeout)))
	var signal [1]byte
	_, err := io.ReadFull(gate, signal[:])
	require.NoError(t, err)
	require.Equal(t, want, signal[0])
}

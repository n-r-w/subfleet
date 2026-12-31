//go:build integration

package codex

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
)

// managedOutputStream selects the turn whose phases are driven by public SSE assertions.
const managedOutputStream = "stream output burst"

// managedOutputFIFO receives explicit releases from the scenario while the turn stays active.
const managedOutputFIFO = "managed-output-stream"

// openManagedOutputGate opens a release FIFO before the turn acknowledges delivery.
func openManagedOutputGate(t *testing.T, home, name string) *os.File {
	t.Helper()
	path := filepath.Join(home, name)
	require.NoError(t, unix.Mkfifo(path, 0o600))
	gate, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, gate.Close()) })
	return gate
}

// managedOutputPhases releases steady output, a context update and settlement separately.
func managedOutputPhases(t *testing.T, gate *os.File, thread, turn string) {
	t.Helper()
	awaitOutputPhase(t, gate, 'b')
	// Alternate output kinds so the actor commits every row without a wall-clock delay.
	const observations = 40
	for i := range observations {
		method, item := framing.AgentDelta, "answer"
		if i%2 != 0 {
			method, item = framing.ReasoningSummaryDelta, "reasoning"
		}
		codexFrame(t, map[string]any{"method": method, "params": map[string]any{
			framing.NativeThreadKey: thread, "turnId": turn, "itemId": item,
			"delta": fmt.Sprintf("piece-%02d", i),
		}})
	}
	awaitOutputPhase(t, gate, 'u')
	compactionTokenUsage(t, thread, turn, 123)
	awaitOutputPhase(t, gate, 't')
	codexFrame(t, map[string]any{
		"method": "thread/tokenUsage/updated",
		"params": map[string]any{
			framing.NativeThreadKey: thread,
			"turnId":                turn,
			"tokenUsage": map[string]any{
				"total": map[string]int{
					"totalTokens":       999,
					"inputTokens":       800,
					"outputTokens":      199,
					"cachedInputTokens": 400,
				},
				"modelContextWindow": nil,
			},
		},
	})
	awaitOutputPhase(t, gate, 's')
	codexTerminal(t, thread, turn, framing.TurnStatusCompleted, "")
}

// awaitOutputPhase bounds the fixture lifetime if the scenario stops at a failed assertion.
func awaitOutputPhase(t *testing.T, gate *os.File, want byte) {
	t.Helper()
	// Bound orphan fixture lifetime across multi-step child launch and queue edits under -race load.
	const outputPhaseWatchdog = 2 * time.Minute
	require.NoError(t, gate.SetReadDeadline(time.Now().Add(outputPhaseWatchdog)))
	var signal [1]byte
	_, err := io.ReadFull(gate, signal[:])
	require.NoError(t, err)
	require.Equal(t, want, signal[0])
}

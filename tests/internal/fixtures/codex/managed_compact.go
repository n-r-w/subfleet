//go:build integration

package codex

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
)

// Compaction controls belong to the opted-in, case-local peer.
const (
	managedCompactionFile = "manual-compact"
	compactionFailureFile = "refuse-compact"
	compactionReplyGate   = "finish"
	compactionHoldInput   = "hold reply"
	compactionTurnID      = "compact-%d"
	compactionGuidanceKey = "workflow"
	compactionStageMarker = "STAGE-COMPACT-FIXTURE"
)

// compactionFileExists reads a case-local fixture control, failing on unexpected I/O errors.
func compactionFileExists(t *testing.T, home, name string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(home, name))
	require.True(t, err == nil || errors.Is(err, os.ErrNotExist), "inspect %s: %v", name, err)
	return err == nil
}

// hasCompactionGuidance looks only for fixture-authored workflow stage data.
func hasCompactionGuidance(t *testing.T, params map[string]any) bool {
	t.Helper()
	context, ok := params["additionalContext"].(map[string]any)
	if !ok {
		return false
	}
	field, ok := context[launch.ServerName].(map[string]any)
	if !ok {
		return false
	}
	value, _ := field["value"].(string)
	return strings.Contains(value, compactionStageMarker)
}

// managedCompactionAnswer gates the busy reply before completing it with ordinary usage.
func managedCompactionAnswer(t *testing.T, gate *os.File, thread, turn, prompt string) {
	t.Helper()
	if prompt == compactionHoldInput {
		// The parent runs an entire multi-session scenario before releasing this turn.
		// Bound orphan lifetime, not the duration of a single MCP request.
		const releaseWatchdog = 2 * time.Minute
		require.NoError(t, gate.SetReadDeadline(time.Now().Add(releaseWatchdog)))
		var signal [1]byte
		_, err := io.ReadFull(gate, signal[:])
		require.NoError(t, err)
	}
	compactionTokenUsage(t, thread, turn, 123)
	const reply = "ordinary reply"
	managedCompleteTurn(t, thread, turn, reply)
}

// openCompactionGate prepares a FIFO before the ready event so a release cannot be lost.
func openCompactionGate(t *testing.T, home string) *os.File {
	t.Helper()
	if !compactionFileExists(t, home, managedCompactionFile) {
		return nil
	}
	path := filepath.Join(home, compactionReplyGate)
	require.NoError(t, unix.Mkfifo(path, 0o600))
	gate, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, gate.Close()) })
	return gate
}

// managedCompaction emits native lifecycle notifications, including pre-ACK frames and usage spikes.
func managedCompaction(t *testing.T, home, thread, turn string, reply func(any)) {
	t.Helper()
	recordManagedWire(t, home, map[string]string{"method": framing.ThreadCompactStart, "thread_id": thread})
	const itemKind, itemID = "contextCompaction", "summary"
	item := map[string]any{"type": itemKind, "id": itemID}
	codexFrame(t, map[string]any{"method": framing.TurnStarted, "params": map[string]any{
		framing.NativeThreadKey: thread, "turn": map[string]string{"id": turn},
	}})
	codexItem(t, framing.ItemStarted, thread, turn, item)
	failed := compactionFileExists(t, home, compactionFailureFile)
	if failed {
		compactionTokenUsage(t, thread, turn, 980)
	} else {
		compactionTokenUsage(t, thread, turn, 31)
	}
	reply(struct{}{})
	codexItem(t, framing.ItemCompleted, thread, turn, item)
	status := framing.TurnStatusCompleted
	if failed {
		status = framing.TurnStatusFailed
	}
	codexTerminal(t, thread, turn, status, "")
}

// compactionTokenUsage emits a request footprint for either a regular or a compaction turn.
func compactionTokenUsage(t *testing.T, thread, turn string, tokens int) {
	t.Helper()
	const tokenUsageUpdated = "thread/tokenUsage/updated"
	codexFrame(t, map[string]any{"method": tokenUsageUpdated, "params": map[string]any{
		framing.NativeThreadKey: thread, "turnId": turn, "tokenUsage": map[string]any{
			"last": map[string]int{"totalTokens": tokens}, "modelContextWindow": 1000,
		},
	}})
}

//go:build integration

package app

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestForegroundDiagnostics checks that only the terminal rendering of the error changes.
//
//nolint:paralleltest // ConfigureLogging changes the process-wide logger.
func TestForegroundDiagnostics(t *testing.T) {
	// Arrange both sinks with an isolated state directory and a shared level threshold.
	var foreground bytes.Buffer
	stateDir := t.TempDir()
	level, closeLogging, err := ConfigureLogging(config.Config{
		Memory:               config.MemoryConfig{},
		Port:                 0,
		Web:                  config.WebConfig{},
		MaxDepth:             0,
		IdleTTLSeconds:       0,
		LogLevel:             "info",
		LogMaxSizeMiB:        10,
		LogMaxArchives:       1,
		AutoArchiveAfterDays: 0,
		WorktreesDir:         "",
		WorktreeBranchPrefix: "",
		StateDir:             stateDir,

		Backends:                  nil,
		Agents:                    nil,
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              config.Permissions{},
	}, &foreground)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, closeLogging()) })
	const (
		target = `subagent "nonexistent-agent" is not configured`
		detail = `: could not read C:\new\agent\"profile"`
		msg    = "MCP tool call failed"
		event  = `retained "event"`
		del    = "refused\x7f"
	)
	cause := errors.New(target + detail + "\n\x1b[31m")

	// Act through the configured daemon logger before and after a level change.
	slog.InfoContext(t.Context(), "subfleet listening", "address", "127.0.0.1:12345")
	level.Set(slog.LevelWarn)
	slog.InfoContext(t.Context(), "below threshold", "error", cause)
	slog.WarnContext(t.Context(), msg, "event", event, "tool", "subagent_start", "error", cause, "session_id", "sf-1")
	slog.WarnContext(t.Context(), msg, "tool", "subagent_start", "error", errors.New(del))

	// Assert readiness is unchanged and the diagnostic keeps context and printable text on one line.
	lines := strings.Split(strings.TrimSuffix(foreground.String(), "\n"), "\n")
	require.Len(t, lines, 3)
	require.Contains(t, lines[0], `level=INFO msg="subfleet listening" address=127.0.0.1:12345`)
	require.Regexp(t, `^time=\S+ `, lines[1])
	require.Contains(
		t,
		lines[1],
		`level=WARN msg="MCP tool call failed" event="retained \"event\"" tool=subagent_start error="`+
			target+detail+`\n\x1b[31m" session_id=sf-1`,
	)
	require.Contains(t, lines[2], `tool=subagent_start error=refused\x7f`)
	require.NotContains(t, lines[2], "\x7f")

	// Assert the same warning is valid JSON and decodes to the original cause and fields.
	file, err := os.ReadFile(filepath.Join(stateDir, "subfleet.log"))
	require.NoError(t, err)
	records := bytes.Split(bytes.TrimSuffix(file, []byte("\n")), []byte("\n"))
	require.Len(t, records, 3)
	var warning map[string]string
	require.NoError(t, json.Unmarshal(records[1], &warning))
	require.NotEmpty(t, warning["time"])
	require.Equal(t, "WARN", warning["level"])
	require.Equal(t, msg, warning["msg"])
	require.Equal(t, event, warning["event"])
	require.Equal(t, "subagent_start", warning["tool"])
	require.Equal(t, "sf-1", warning["session_id"])
	require.Equal(t, cause.Error(), warning["error"])
	var unquoted map[string]string
	require.NoError(t, json.Unmarshal(records[2], &unquoted))
	require.Equal(t, del, unquoted["error"])

	// Arrange credentials copied into launch metadata and a backend error.
	credential := "sfo_" + strings.Repeat("a", 64)
	owner := "sfo_" + strings.Repeat("b", 64)
	failure := errors.New("open /work/" + owner + ": permission denied")

	// Act through the same handlers for a launch and its failure.
	level.Set(slog.LevelDebug)
	slog.DebugContext(t.Context(), "launch", "description", "check "+credential)
	slog.WarnContext(t.Context(), msg, "error", failure)

	// Assert both sinks retain the full original description and cause.
	file, err = os.ReadFile(filepath.Join(stateDir, "subfleet.log"))
	require.NoError(t, err)
	for _, output := range []string{foreground.String(), string(file)} {
		require.Contains(t, output, "check "+credential)
		require.Contains(t, output, failure.Error())
	}
}

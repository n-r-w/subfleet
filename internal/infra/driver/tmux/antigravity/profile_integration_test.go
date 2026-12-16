//go:build integration

package antigravity

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// TestRestoreSettledReturnsNilObserver verifies that settled recovery returns an untyped nil tmux.Observer.
func TestRestoreSettledReturnsNilObserver(t *testing.T) {
	t.Parallel()
	// Arrange a persisted transcript with an acknowledged input record and matching checkpoint.
	const id = "abcd1234"
	data := t.TempDir()
	logsDir := t.TempDir()
	logPath := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(logPath), 0o700))

	rawBackend, err := json.Marshal(backendSettings{
		DataDir:   data,
		AgentsDir: t.TempDir(),
	})
	require.NoError(t, err)
	prof := defaultProfile(logsDir)
	sess, err := prof.PrepareSession("sf-test", tmux.LaunchContext{
		CWD:             data,
		BackendID:       id,
		Model:           "",
		Effort:          "",
		ManagedAgent:    "",
		ExtraArgs:       nil,
		BackendSettings: rawBackend,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	defer func() { _ = sess.Close() }()

	obs, err := sess.Begin(t.Context(), id, "")
	require.NoError(t, err)
	const record = `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"hi"}` + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(record), 0o600))
	saved, err := obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	require.NotEmpty(t, saved)

	// Act by restoring in settled mode (active=false).
	restored, err := sess.Restore(t.Context(), id, saved, false)

	// Assert that no error occurred and the returned tmux.Observer interface is an untyped nil.
	require.NoError(t, err)
	var want tmux.Observer
	require.Equal(t, want, restored)
}

// TestRuntimeStateValidationRestorationAndReadyGating verifies State, runtime validation, restoration, and Ready.
func TestRuntimeStateValidationRestorationAndReadyGating(t *testing.T) {
	t.Parallel()

	// Arrange an Antigravity profile and prepared session with a private logs directory.
	const target = "sf-aaaaaaaaaaaaaaaaaaaaaaaaaa"
	dataDir := t.TempDir()
	agentsDir := t.TempDir()
	logsDir := filepath.Join(t.TempDir(), "tmux-logs")
	rawBackend, err := json.Marshal(backendSettings{
		DataDir:   dataDir,
		AgentsDir: agentsDir,
	})
	require.NoError(t, err)
	launchCtx := tmux.LaunchContext{
		CWD:             dataDir,
		BackendID:       "",
		Model:           "",
		Effort:          "",
		ManagedAgent:    "",
		ExtraArgs:       nil,
		BackendSettings: rawBackend,
		RoleSettings:    nil,
	}
	prof := defaultProfile(logsDir)

	sess, err := prof.PrepareSession(target, launchCtx)
	require.NoError(t, err)

	// Act by encoding runtime state and validating both matching and tampered state payloads.
	stateBytes, err := sess.State()
	require.NoError(t, err)
	expectedLog := filepath.Join(logsDir, target+".log")
	require.JSONEq(t, `{"log_path":"`+expectedLog+`"}`, string(stateBytes))
	require.NoError(t, prof.ValidateRuntime(target, stateBytes))
	require.Error(t, prof.ValidateRuntime(target, []byte(`not-json`)))
	require.Error(t, prof.ValidateRuntime(target, []byte(`{"log_path":"/tmp/wrong.log"}`)))

	// Act by checking Ready with initial=true (requires launch log marker) vs initial=false (screen only).
	const readyScreen = "> \n? for shortcuts\n"
	initReady, err := sess.Ready(readyScreen, true)
	require.NoError(t, err)
	require.False(t, initReady.Ready)
	laterReady, err := sess.Ready(readyScreen, false)
	require.NoError(t, err)
	require.True(t, laterReady.Ready)

	// Act by writing the launch log file, restoring the session, and releasing runtime artifacts.
	require.NoError(t, os.WriteFile(expectedLog, []byte("experiment refresh\n"), 0o600))
	restoredSess, err := prof.RestoreSession(target, launchCtx, stateBytes)
	require.NoError(t, err)
	restoredState, err := restoredSess.State()
	require.NoError(t, err)
	require.JSONEq(t, string(stateBytes), string(restoredState))
	_, err = prof.RestoreSession(target, launchCtx, []byte(`{"log_path":"/tmp/wrong.log"}`))
	require.Error(t, err)

	require.Error(t, prof.ReleaseRuntime(target, []byte(`{"log_path":"/tmp/wrong.log"}`)))
	require.NoError(t, prof.ReleaseRuntime(target, stateBytes))
	_, statErr := os.Stat(expectedLog)
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

//go:build integration

package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/acp"
	"github.com/n-r-w/subfleet/internal/driver/acp/submission"
)

// TestAntigravityConfigDecoding verifies defaults, data_dir rejection, flag conflicts, use_agent, and mode allowlist.
func TestAntigravityConfigDecoding(t *testing.T) {
	t.Parallel()

	// Arrange an ACP config decoder with the Antigravity profile.
	dec := acp.NewConfigDecoder(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(),
	})
	dir := t.TempDir()
	loadYAML := func(name, content string) (policy.Config, error) {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		return config.Load(p, map[driver.Kind]config.DriverConfigDecoder{
			driver.ACP: dec,
		}, nil)
	}

	// Act by loading a valid Antigravity ACP configuration with default bin, custom agents_dir, and all allowed modes.
	cfg, err := loadYAML("valid.yaml", `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy_default:
    type: acp
    profile: antigravity
    agents_dir: ./agents
    extra_args: ["--add-dir", "/tmp"]
  agy_custom_retry:
    type: acp
    profile: antigravity
    agents_dir: ./agents
    startup_retry_max_attempts: 3
    startup_retry_initial_delay_seconds: 0.25
    startup_retry_multiplier: 1.5
    startup_retry_timeout_seconds: 12.5
agents:
  instructed:
    backend: agy_default
    description: Instructed worker
    mode: accept-edits
    instructions: Follow rules.
  restricted:
    backend: agy_default
    description: Restricted worker
    mode: plan
    tools: [read_file]
  native_agent:
    backend: agy_default
    description: Native agent worker
    mode: default
    use_agent: reviewer
  auto_mode:
    backend: agy_default
    description: Auto mode worker
    mode: auto
callers:
  default:
    allowed_agents: [instructed, restricted, native_agent, auto_mode]
`)

	// Assert defaults and decoded backend settings.
	require.NoError(t, err)
	require.Equal(t, "agy", cfg.Backends["agy_default"].Bin)
	mdp, ok := Registration().Profile.(acp.ManagedDefinitionProfile)
	require.True(t, ok)
	agentsDir, err := mdp.AgentsDir(cfg.Backends["agy_default"].Settings)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "agents"), agentsDir)
	customAgentsDir, err := mdp.AgentsDir(cfg.Backends["agy_custom_retry"].Settings)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "agents"), customAgentsDir)

	// Act and assert invalid configurations are rejected cleanly.
	invalidCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "rejects data_dir",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, data_dir: ./data}
agents:
  w: {backend: agy, description: w}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "data_dir",
		},
		{
			name: "rejects forbidden extra_args flag",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, extra_args: ["--log-file", "/tmp/x.log"]}
agents:
  w: {backend: agy, description: w}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "--log-file",
		},
		{
			name: "rejects conflicting --agent with use_agent",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, extra_args: ["--agent", "other"]}
agents:
  w: {backend: agy, description: w, use_agent: reviewer}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "--agent",
		},
		{
			name: "rejects conflicting --agent with tools",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, extra_args: ["--agent=other"]}
agents:
  w: {backend: agy, description: w, tools: [read_file]}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "--agent",
		},
		{
			name: "rejects use_agent with instructions",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity}
agents:
  w: {backend: agy, description: w, use_agent: reviewer, instructions: nope}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "use_agent",
		},
		{
			name: "rejects use_agent with tools",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity}
agents:
  w: {backend: agy, description: w, use_agent: reviewer, tools: [read_file]}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "use_agent",
		},
		{
			name: "rejects yolo mode",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity}
agents:
  w: {backend: agy, description: w, mode: yolo}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "yolo",
		},
		{
			name: "rejects auto_edit mode",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity}
agents:
  w: {backend: agy, description: w, mode: auto_edit}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "auto_edit",
		},
		{
			name: "rejects startup_retry_max_attempts below 1",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, startup_retry_max_attempts: 0}
agents:
  w: {backend: agy, description: w}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "startup_retry_max_attempts",
		},
		{
			name: "rejects non-positive startup_retry_initial_delay_seconds",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, startup_retry_initial_delay_seconds: 0}
agents:
  w: {backend: agy, description: w}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "startup_retry_initial_delay_seconds",
		},
		{
			name: "rejects startup_retry_multiplier below 1",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, startup_retry_multiplier: 0.5}
agents:
  w: {backend: agy, description: w}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "startup_retry_multiplier",
		},
		{
			name: "rejects non-positive startup_retry_timeout_seconds",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, startup_retry_timeout_seconds: -1}
agents:
  w: {backend: agy, description: w}
callers:
  default: {allowed_agents: [w]}
`,
			wantErr: "startup_retry_timeout_seconds",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, loadErr := loadYAML(tc.name+".yaml", tc.yaml)
			require.Error(t, loadErr)
			require.Contains(t, loadErr.Error(), tc.wantErr)
		})
	}
}

// TestPrivateLogFileAndTailEnrichment verifies private log permissions, cleanup, and turn-offset tail lookup.
func TestPrivateLogFileAndTailEnrichment(t *testing.T) {
	t.Parallel()

	// Arrange a private logs directory and prepare a per-launch log file.
	reg := Registration()
	dlp, ok := reg.Profile.(acp.DiagnosticLogProfile)
	require.True(t, ok)

	logsDir := filepath.Join(t.TempDir(), "acp-logs")
	logPath, cleanup, err := dlp.PrepareLogFile(logsDir, "sf-42")
	require.NoError(t, err)

	// Assert directory has 0o700 permissions and log file has 0o600 permissions.
	dirInfo, err := os.Stat(logsDir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())
	fileInfo, err := os.Stat(logPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm())

	// Arrange an earlier turn log entry (must be ignored by offset) and a current-turn verification entry.
	oldLine := `{"validation_url":"https://accounts.google.com/old-stale"}` + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(oldLine), 0o600))
	offset := dlp.LogOffset(logPath)
	require.Equal(t, int64(len(oldLine)), offset)

	newLine := `{"error":"VALIDATION_REQUIRED",` +
		`"validation_url":"https:\/\/accounts.google.com\/verify?t=1\u0026x=2"}` + "\n"
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(newLine)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Act by classifying a Verification Required notice using the recorded pre-turn offset.
	out := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "⚠ Verification Required",
	}, logPath, offset)

	// Assert the verification URL from after the offset was extracted and old log bytes were ignored.
	require.Error(t, out.Failure)
	require.Contains(t, out.Failure.Error(), "Verification URL: https://accounts.google.com/verify?t=1&x=2")
	require.NotContains(t, out.Failure.Error(), "old-stale")
	require.Len(t, out.Diagnostics, 1)
	require.Contains(t, out.Diagnostics[0], "Verification URL: https://accounts.google.com/verify?t=1&x=2")

	// Act by appending a poisoned-session log line after a new offset and classifying a generic executor error.
	offset2 := dlp.LogOffset(logPath)
	f2, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f2.WriteString("ERROR INVALID_THINKING_SIGNATURE while continuing trajectory\n")
	require.NoError(t, err)
	require.NoError(t, f2.Close())

	out2 := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "⚠ agent executor error: request failed",
	}, logPath, offset2)

	// Assert poisoned-session detail was recovered from the log tail and NonResumable was set.
	require.Error(t, out2.Failure)
	require.True(t, out2.NonResumable)
	require.Contains(t, out2.Failure.Error(), "INVALID_THINKING_SIGNATURE")

	// Act by writing an unrelated validation_url to the log tail and classifying a non-verification timeout.
	offset3 := dlp.LogOffset(logPath)
	f3, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f3.WriteString(`{"validation_url":"https://accounts.google.com/unrelated"}` + "\n")
	require.NoError(t, err)
	require.NoError(t, f3.Close())

	out3 := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "⚠ agent executor error: upstream timeout",
	}, logPath, offset3)

	// Assert unrelated validation_url is NOT attached to a non-verification failure.
	require.Error(t, out3.Failure)
	require.NotContains(t, out3.Failure.Error(), "Verification URL:")
	require.NotContains(t, out3.Failure.Error(), "unrelated")

	// Act by classifying an empty end_turn with non-poisoned log text (must remain completed).
	outEmptyOK := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "",
	}, logPath, offset3)
	require.NoError(t, outEmptyOK.Failure)
	require.False(t, outEmptyOK.NonResumable)

	// Act by writing a poisoned-session line after a new offset and classifying an empty end_turn.
	offset4 := dlp.LogOffset(logPath)
	f4, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f4.WriteString("ERROR Failed to rebuild agent: corrupted trajectory\n")
	require.NoError(t, err)
	require.NoError(t, f4.Close())

	outEmptyPoison := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "",
	}, logPath, offset4)

	// Assert empty end_turn with poisoned log entry settles as failed + Diagnostic + NonResumable.
	require.Error(t, outEmptyPoison.Failure)
	require.True(t, outEmptyPoison.NonResumable)
	require.Contains(t, outEmptyPoison.Failure.Error(), "Failed to rebuild agent")
	require.Len(t, outEmptyPoison.Diagnostics, 1)

	// Act: retry-only filtered turn (AccumulatedText == "") with a poisoned log entry settles as failed + NonResumable.
	outRetryPoison := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "⚠ Model produced invalid output.",
	}, logPath, offset4)
	require.Error(t, outRetryPoison.Failure)
	require.True(t, outRetryPoison.NonResumable)
	require.Contains(t, outRetryPoison.Failure.Error(), "Failed to rebuild agent")
	require.Len(t, outRetryPoison.Diagnostics, 1)

	// Control: retry notice followed by real answer still settles as completed even with a poisoned log line.
	outRetryOK := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "recovered answer",
		RawAssistantText: "⚠ Model produced invalid output.\nrecovered answer",
	}, logPath, offset4)
	require.NoError(t, outRetryOK.Failure)
	require.False(t, outRetryOK.NonResumable)
	require.Equal(t, "recovered answer", outRetryOK.Response)

	// Act: log tail has an earlier unrelated validation_url and a later VALIDATION_REQUIRED record with its own URL.
	offset5 := dlp.LogOffset(logPath)
	f5, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f5.WriteString(
		`{"info":"unrelated","validation_url":"https://accounts.google.com/wrong-earlier"}` + "\n" +
			`{"error":"VALIDATION_REQUIRED","validation_url":"https://accounts.google.com/right-later"}` + "\n",
	)
	require.NoError(t, err)
	require.NoError(t, f5.Close())

	outCorrelated := reg.Profile.ClassifyTurn(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: "⚠ Verification Required",
	}, logPath, offset5)
	require.Error(t, outCorrelated.Failure)
	require.Contains(t, outCorrelated.Failure.Error(), "Verification URL: https://accounts.google.com/right-later")
	require.NotContains(t, outCorrelated.Failure.Error(), "wrong-earlier")

	// Act by invoking cleanup and assert the private log file is removed idempotently.
	require.NoError(t, cleanup())
	_, statErr := os.Stat(logPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	require.NoError(t, cleanup())
}

// TestAutoUpdateEnvDefaultAndOverride verifies AGY_CLI_DISABLE_AUTO_UPDATE=true default and backend.Env override.
func TestAutoUpdateEnvDefaultAndOverride(t *testing.T) {
	t.Parallel()

	// Arrange a fake agy probe script that records AGY_CLI_DISABLE_AUTO_UPDATE to a marker file.
	dir := t.TempDir()
	marker := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "agy")
	const body = `#!/bin/sh
set -eu
printf '%s' "${AGY_CLI_DISABLE_AUTO_UPDATE:-unset}" > "$MARKER_FILE"
echo "antigravity CLI version: 1.5.25"
`
	require.NoError(t, os.WriteFile(script, []byte(body), 0o700))

	svc := acp.New(filepath.Join(dir, "acp-logs"), map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(),
	})

	// Act with default environment (no override in backend.Env).
	avail := svc.CheckAvailability(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       script,
		ExtraArgs: nil,
		Env:       map[string]string{"MARKER_FILE": marker},
		Settings:  nil,
	})

	// Assert availability succeeds with verified version and AGY_CLI_DISABLE_AUTO_UPDATE=true.
	require.NoError(t, avail.Failure)
	require.Equal(t, "1.5.25", avail.Version)
	require.Equal(t, HandlerID, avail.HandlerID)
	gotEnv, err := os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, "true", string(gotEnv))

	// Act with explicit backend.Env override AGY_CLI_DISABLE_AUTO_UPDATE=false.
	avail = svc.CheckAvailability(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       script,
		ExtraArgs: nil,
		Env: map[string]string{
			"MARKER_FILE":        marker,
			disableAutoUpdateEnv: "false",
		},
		Settings: nil,
	})

	// Assert explicit override took effect.
	require.NoError(t, avail.Failure)
	gotEnv, err = os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, "false", string(gotEnv))
}

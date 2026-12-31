//go:build integration

package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestAntigravityConfigDecoding verifies defaults, data_dir rejection, flag conflicts, use_agent, and mode allowlist.
func TestAntigravityConfigDecoding(t *testing.T) {
	t.Parallel()

	// Arrange an ACP config decoder with the Antigravity profile.
	dec := acp.NewConfigDecoder(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(""),
	})
	dir := t.TempDir()
	loadYAML := func(name, content string) (policy.Config, error) {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		return config.Load(p, map[driver.Kind]config.DriverConfigDecoder{
			driver.ACP: dec,
		}, nil, nil)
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
    verification_retry_max_attempts: 4
    verification_retry_initial_delay_seconds: 2.5
    verification_retry_multiplier: 1.5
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

`)

	// Assert defaults and decoded backend settings.
	require.NoError(t, err)
	require.Equal(t, "agy", cfg.Backends["agy_default"].Bin)
	mdp, ok := Registration("").Profile.(acp.ManagedDefinitionProfile)
	require.True(t, ok)
	agentsDir, err := mdp.AgentsDir(cfg.Backends["agy_default"].Settings)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "agents"), agentsDir)
	customAgentsDir, err := mdp.AgentsDir(cfg.Backends["agy_custom_retry"].Settings)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "agents"), customAgentsDir)
	customVerifyRetry, err := loadVerificationRetry(cfg.Backends["agy_custom_retry"].Settings)
	require.NoError(t, err)
	require.Equal(t, verificationRetrySettings{
		MaxAttempts:         4,
		InitialDelaySeconds: 2.5,
		Multiplier:          1.5,
	}, customVerifyRetry)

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
`,
			wantErr: "startup_retry_timeout_seconds",
		},
		{
			name: "rejects verification_retry_max_attempts below 1",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, verification_retry_max_attempts: 0}
agents:
  w: {backend: agy, description: w}
`,
			wantErr: "verification_retry_max_attempts",
		},
		{
			name: "rejects non-positive verification_retry_initial_delay_seconds",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, verification_retry_initial_delay_seconds: 0}
agents:
  w: {backend: agy, description: w}
`,
			wantErr: "verification_retry_initial_delay_seconds",
		},
		{
			name: "rejects verification_retry_multiplier below 1",
			yaml: `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  agy: {type: acp, profile: antigravity, verification_retry_multiplier: 0.5}
agents:
  w: {backend: agy, description: w}
`,
			wantErr: "verification_retry_multiplier",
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

	// Arrange a private logs directory and prepare a per-launch Antigravity session.
	logsDir := filepath.Join(t.TempDir(), "acp-logs")
	reg := Registration(logsDir)

	sess, err := reg.Profile.PrepareSession(acp.LaunchContext{
		Snapshot:  acp.LaunchSnapshot{},
		SessionID: "sf-42",
		CWD:       t.TempDir(),
	})
	require.NoError(t, err)
	agySess, ok := sess.(*launchSession)
	require.True(t, ok)
	logPath := agySess.logPath

	// Assert directory has 0o700 permissions and log file has 0o600 permissions.
	dirInfo, err := os.Stat(logsDir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())
	fileInfo, err := os.Stat(logPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm())

	runTurn := func(rawBlocks []string, accumulated string) submission.TurnOutcome {
		filter := sess.NewBlockFilter()
		for _, block := range rawBlocks {
			_, _ = filter(execution.Text, block)
		}
		return sess.ClassifyTurn(submission.TurnInput{
			StopReason:      submission.StopReasonEndTurn,
			RPCError:        nil,
			AccumulatedText: accumulated,
			OpenText:        "",
		})
	}

	// Arrange an earlier turn log entry (must be ignored by offset) and a current-turn verification entry.
	oldLine := `{"validation_url":"https://accounts.google.com/old-stale"}` + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(oldLine), 0o600))
	sess.BeforeTurn()
	require.Equal(t, int64(len(oldLine)), agySess.logOffset)

	newLine := `{"error":"VALIDATION_REQUIRED",` +
		`"validation_url":"https:\/\/accounts.google.com\/verify?t=1\u0026x=2"}` + "\n"
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(newLine)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Act by classifying a Verification Required notice using the recorded pre-turn offset.
	out := runTurn([]string{"⚠ Verification Required"}, "")

	// Assert the verification URL from after the offset was extracted and old log bytes were ignored.
	require.Error(t, out.Failure)
	require.Contains(t, out.Failure.Error(), "Verification URL: https://accounts.google.com/verify?t=1&x=2")
	require.NotContains(t, out.Failure.Error(), "old-stale")
	require.Len(t, out.Diagnostics, 1)
	require.Contains(t, out.Diagnostics[0], "Verification URL: https://accounts.google.com/verify?t=1&x=2")

	// Act by appending a poisoned-session log line after a new offset and classifying a generic executor error.
	sess.BeforeTurn()
	f2, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f2.WriteString("ERROR INVALID_THINKING_SIGNATURE while continuing trajectory\n")
	require.NoError(t, err)
	require.NoError(t, f2.Close())

	out2 := runTurn([]string{"⚠ agent executor error: request failed"}, "")

	// Assert poisoned-session detail was recovered from the log tail and NonResumable was set.
	require.Error(t, out2.Failure)
	require.True(t, out2.NonResumable)
	require.Contains(t, out2.Failure.Error(), "INVALID_THINKING_SIGNATURE")

	// Act by writing an unrelated validation_url to the log tail and classifying a non-verification timeout.
	sess.BeforeTurn()
	f3, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f3.WriteString(`{"validation_url":"https://accounts.google.com/unrelated"}` + "\n")
	require.NoError(t, err)
	require.NoError(t, f3.Close())

	out3 := runTurn([]string{"⚠ agent executor error: upstream timeout"}, "")

	// Assert unrelated validation_url is NOT attached to a non-verification failure.
	require.Error(t, out3.Failure)
	require.NotContains(t, out3.Failure.Error(), "Verification URL:")
	require.NotContains(t, out3.Failure.Error(), "unrelated")

	// Act by classifying an empty end_turn with non-poisoned log text (must remain completed).
	outEmptyOK := runTurn(nil, "")
	require.NoError(t, outEmptyOK.Failure)
	require.False(t, outEmptyOK.NonResumable)

	// Act by writing a poisoned-session line after a new offset and classifying an empty end_turn.
	sess.BeforeTurn()
	f4, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f4.WriteString("ERROR Failed to rebuild agent: corrupted trajectory\n")
	require.NoError(t, err)
	require.NoError(t, f4.Close())

	outEmptyPoison := runTurn(nil, "")

	// Assert empty end_turn with poisoned log entry settles as failed + Diagnostic + NonResumable.
	require.Error(t, outEmptyPoison.Failure)
	require.True(t, outEmptyPoison.NonResumable)
	require.Contains(t, outEmptyPoison.Failure.Error(), "Failed to rebuild agent")
	require.Len(t, outEmptyPoison.Diagnostics, 1)

	// Act: retry-only filtered turn (AccumulatedText == "") with a poisoned log entry settles as failed + NonResumable.
	outRetryPoison := runTurn([]string{"⚠ Model produced invalid output."}, "")
	require.Error(t, outRetryPoison.Failure)
	require.True(t, outRetryPoison.NonResumable)
	require.Contains(t, outRetryPoison.Failure.Error(), "Failed to rebuild agent")
	require.Len(t, outRetryPoison.Diagnostics, 1)

	// Control: retry notice followed by real answer still settles as completed even with a poisoned log line.
	outRetryOK := runTurn([]string{"⚠ Model produced invalid output.\nrecovered answer"}, "recovered answer")
	require.NoError(t, outRetryOK.Failure)
	require.False(t, outRetryOK.NonResumable)
	require.Equal(t, "recovered answer", outRetryOK.Response)

	// Act: log tail has an earlier unrelated validation_url and a later VALIDATION_REQUIRED record with its own URL.
	sess.BeforeTurn()
	f5, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f5.WriteString(
		`{"info":"unrelated","validation_url":"https://accounts.google.com/wrong-earlier"}` + "\n" +
			`{"error":"VALIDATION_REQUIRED","validation_url":"https://accounts.google.com/right-later"}` + "\n",
	)
	require.NoError(t, err)
	require.NoError(t, f5.Close())

	outCorrelated := runTurn([]string{"⚠ Verification Required"}, "")
	require.Error(t, outCorrelated.Failure)
	require.Contains(t, outCorrelated.Failure.Error(), "Verification URL: https://accounts.google.com/right-later")
	require.NotContains(t, outCorrelated.Failure.Error(), "wrong-earlier")

	// Act by invoking Close and assert the private log file is removed idempotently.
	require.NoError(t, sess.Close())
	_, statErr := os.Stat(logPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	require.NoError(t, sess.Close())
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
echo "antigravity CLI version: 1.6.6"
`
	require.NoError(t, testfs.WriteExecutable(script, []byte(body)))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(filepath.Join(dir, "acp-logs")),
	}, "test")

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
	require.Equal(t, "1.6.6", avail.Version)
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

// TestCleanupStaleLogs verifies Antigravity startup cleanup removes stale files while keeping subdirectories intact.
func TestCleanupStaleLogs(t *testing.T) {
	t.Parallel()

	// Arrange a non-existent Antigravity logs directory first.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	missingCleaner, ok := Registration(missingDir).Profile.(acp.StartupCleaner)
	require.True(t, ok)

	// Act and Assert on non-existent directory.
	require.NoError(t, missingCleaner.CleanupStale(t.Context()))

	// Arrange an existing logs directory with stale files and a subdirectory.
	logsDir := t.TempDir()
	staleFile := filepath.Join(logsDir, "stale.log")
	subDir := filepath.Join(logsDir, "nested")
	require.NoError(t, os.WriteFile(staleFile, []byte("old"), 0o600))
	require.NoError(t, os.Mkdir(subDir, 0o700))

	cleaner, ok := Registration(logsDir).Profile.(acp.StartupCleaner)
	require.True(t, ok)

	// Act by running startup cleanup.
	require.NoError(t, cleaner.CleanupStale(t.Context()))

	// Assert stale file is deleted while subdirectory remains intact.
	_, err := os.Stat(staleFile)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(subDir)
	require.NoError(t, err)
}

// TestModelThinkingLevelsProbe verifies `agy models` probing, parsing, and non-fatal failure handling.
func TestModelThinkingLevelsProbe(t *testing.T) {
	// Arrange competing executables on the daemon and backend PATHs.
	const bin = "agy-fixture"
	daemonDir, dir := t.TempDir(), t.TempDir()
	t.Setenv("PATH", daemonDir)
	const daemonBody = "#!/bin/sh\nprintf 'gemini-4-neon-max\\tWrong executable\\n'\n"
	require.NoError(t, testfs.WriteExecutable(filepath.Join(daemonDir, bin), []byte(daemonBody)))
	script := filepath.Join(dir, bin)
	const body = `#!/bin/sh
set -eu
if [ "${1:-}" = "models" ]; then
  echo "Fetching available models..."
  printf 'gemini-4-neon-high\tGemini Neon (High)\n'
  printf 'gemini-4-neon-low\tGemini Neon (Low)\n'
  # Put one valid row beyond the version probe's 64 KiB diagnostic limit.
  i=0
  while [ "$i" -lt 4096 ]; do
    printf 'irrelevant-model\tNot an advertised model\n'
    i=$((i + 1))
  done
  printf 'gemini-helium-medium\tGemini Helium (Medium)\n'
  exit 0
fi
exit 1
`
	require.NoError(t, testfs.WriteExecutable(script, []byte(body)))

	p, ok := Registration(filepath.Join(dir, "acp-logs")).Profile.(acp.ModelThinkingProfile)
	require.True(t, ok)
	models := []string{"gemini-4-neon", "gemini-helium"}

	// Act by probing the bare executable with a configured PATH.
	got := p.ModelThinkingLevels(t.Context(), bin, map[string]string{"PATH": dir}, models)

	// Assert that only the configured catalog contributes tiers, including its late row.
	expected := map[string][]string{
		"gemini-4-neon": {"low", "high"},
		"gemini-helium": {"medium"},
	}
	require.Equal(t, expected, got)

	// Arrange a failing executable.
	failScript := filepath.Join(dir, "agy-fail")
	require.NoError(t, testfs.WriteExecutable(failScript, []byte("#!/bin/sh\nexit 1\n")))

	// Act by probing the failing executable directly.
	got = p.ModelThinkingLevels(t.Context(), failScript, nil, models)

	// Assert failure is non-fatal and does not produce a catalog.
	require.Nil(t, got)
}

// TestProbeModelCatalog verifies standalone `agy models` catalog probing through acp.Service,
// including PATH resolution, AGY_CLI_DISABLE_AUTO_UPDATE default, empty/failure errors, secret redaction,
// and context cancellation.
func TestProbeModelCatalog(t *testing.T) {
	t.Parallel()

	// Arrange a fake agy binary supporting --version and models subcommands.
	dir := t.TempDir()
	envMarker := filepath.Join(dir, "auto-update.txt")
	binName := "agy-catalog-fixture"
	script := filepath.Join(dir, binName)
	const body = `#!/bin/sh
set -eu
if [ "${1:-}" = "--version" ]; then
  echo "antigravity CLI version: 1.6.6"
  exit 0
fi
if [ "${1:-}" = "models" ]; then
  printf '%s' "${AGY_CLI_DISABLE_AUTO_UPDATE:-unset}" > "${ENV_MARKER:-/dev/null}"
  case "${PROBE_MODE:-ok}" in
    ok)
      echo "Fetching available models..."
      printf 'gemini-4-neon-xhigh\tGemini Neon (XHigh)\n'
      printf 'gemini-4-neon-high\tGemini Neon (High)\n'
      printf 'gemini-pro-orchestrator-neon\tOrchestrator (Neon)\n'
      printf 'gemini-pro-orchestrator\tOrchestrator (Carbon)\n'
      printf 'claude-opus-5-5-low\tClaude Opus 5.5 (Low)\n'
      exit 0
      ;;
    empty)
      echo "Fetching available models..."
      exit 0
      ;;
    fail)
      echo "HTTP 401 Authorization: Bearer leak-bearer-token secret=${CUSTOM_API_KEY:-}" >&2
      exit 1
      ;;
    hang)
      exec sleep 30
      ;;
  esac
fi
exit 1
`
	require.NoError(t, testfs.WriteExecutable(script, []byte(body)))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(filepath.Join(dir, "acp-logs")),
	}, "test")
	makeSettings := func(mode string) executionuc.ManagedSettings {
		return executionuc.ManagedSettings{
			Choice: policy.ManagedOrchestrator{
				Backend:        "agy",
				Model:          "",
				Thinking:       "",
				Instructions:   "",
				Tools:          mo.None[[]string](),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
			Backend: policy.Backend{
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       binName,
				ExtraArgs: nil,
				Env: map[string]string{
					"PATH":           dir + ":" + os.Getenv("PATH"),
					"ENV_MARKER":     envMarker,
					"PROBE_MODE":     mode,
					"CUSTOM_API_KEY": "secret-env-key-999",
				},
				Settings: nil,
			},
			ServerSettings: nil,
			IdleTTLSeconds: 0,
			ManagedAgent:   "",
			LaunchOverride: mo.None[chat.Selection](),
		}
	}

	// Act & Assert: Antigravity supports catalog probing and parses TSV output into a CatalogSnapshot.
	require.True(t, svc.SupportsCatalogProbe(makeSettings("ok")))
	snap, err := svc.ProbeModelCatalog(t.Context(), makeSettings("ok"))
	require.NoError(t, err)
	require.Equal(t, chat.CatalogSnapshot{
		Models: []chat.Model{
			{Name: "gemini-4-neon", Thinking: []string{"high", "xhigh"}, ModelOnly: true},
			{Name: "gemini-pro-orchestrator-neon", Thinking: nil, ModelOnly: true},
			{Name: "gemini-pro-orchestrator", Thinking: nil, ModelOnly: true},
			{Name: "claude-opus-5-5", Thinking: []string{"low"}, ModelOnly: true},
		},
		Images:     nil,
		ImageKnown: false,
	}, snap)
	gotAutoUpdate, readErr := os.ReadFile(envMarker)
	require.NoError(t, readErr)
	require.Equal(t, "true", string(gotAutoUpdate))

	// Act & Assert: header-only output with 0 parsed models returns an explicit error.
	_, err = svc.ProbeModelCatalog(t.Context(), makeSettings("empty"))
	require.Error(t, err)

	// Act & Assert: failing probe returns a redacted error with neither secret env nor Bearer token leaked.
	_, err = svc.ProbeModelCatalog(t.Context(), makeSettings("fail"))
	require.Error(t, err)
	require.NotContains(t, err.Error(), "leak-bearer-token")
	require.NotContains(t, err.Error(), "secret-env-key-999")
	require.Contains(t, err.Error(), "[redacted]")

	// Act & Assert: canceled or timed-out context stops the probe promptly and returns an error.
	cancelCtx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	_, err = svc.ProbeModelCatalog(cancelCtx, makeSettings("hang"))
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

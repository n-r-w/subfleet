//go:build integration

package antigravity

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// fakeAntigravityTextGenPeer installs a shell fake agy ACP peer capturing argv, env, log path, and agent file.
func fakeAntigravityTextGenPeer(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "fake-agy-textgen")
	script := `#!/bin/sh
if [ -n "${ARGS_FILE:-}" ]; then
  printf '%s\n' "$@" > "$ARGS_FILE"
fi
if [ -n "${ENV_FILE:-}" ]; then
  printf 'AUTO_UPDATE=%s\n' "${AGY_CLI_DISABLE_AUTO_UPDATE:-}" > "$ENV_FILE"
fi
log_file=""
agent_name=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --log-file)
      log_file="$2"
      shift 2
      ;;
    --agent)
      agent_name="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
if [ -n "${AGENT_COPY_FILE:-}" ] && [ -n "${AGENTS_DIR:-}" ] && [ -n "$agent_name" ]; then
  /bin/cp "$AGENTS_DIR/$agent_name.md" "$AGENT_COPY_FILE"
fi
if [ -n "${LOG_PATH_FILE:-}" ]; then
  printf '%s' "$log_file" > "$LOG_PATH_FILE"
fi
emit_chunk() {
  printf '%s%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1",' \
    '"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"' \
    "$1"'"}}}}'
}
emit_usage() {
  printf '%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1",' \
    '"update":{"sessionUpdate":"usage_update","used":64,"size":4096}}}'
}
opts_open='[{"id":"model","category":"model","currentValue":"m1"},{"id":"thinking_level","currentValue":"medium"}]'
if [ "${PEER_MODE:-}" = "empty-catalog" ]; then
  opts_open='[]'
fi
opts_set='[{"id":"model","category":"model","currentValue":"m1"},{"id":"thinking_level","currentValue":"low"}]'
while IFS= read -r line; do
  if [ -n "${TRANSCRIPT_FILE:-}" ]; then
    printf '%s\n' "$line" >> "$TRANSCRIPT_FILE"
  fi
  id=$(printf '%s\n' "$line" | /bin/sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":'"$id"',"result":{"protocolVersion":1,' \
        '"agentCapabilities":{"_meta":{"antigravity":{"systemPrompt":{"append":true}}}}}}'
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-sess-1","configOptions":%s}}\n' \
        "$id" "$opts_open"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":%s}}\n' "$id" "$opts_set"
      ;;
    *'"method":"session/prompt"'*)
      case "$PEER_MODE" in
        ok)
          emit_chunk "Fix login redirect loop"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        quota)
          emit_chunk "⚠ Individual quota reached. Try again later."
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        quota-split-usage)
          emit_chunk "⚠ Individual "
          emit_usage
          emit_chunk "quota reached. Try again later."
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        verification)
          if [ -n "$log_file" ]; then
            printf 'ERROR VALIDATION_REQUIRED {"validation_url":"https://verify.example.test/check"}\n' >> "$log_file"
          fi
          emit_chunk "⚠ Verification Required"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
      esac
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))
	return bin
}

// TestAntigravityGenerateTextIsolationAndCleanup verifies agy one-shot flags (no skip-permissions),
// tools:[] agent file creation and targeted cleanup (preserving unrelated files), and _meta system prompt delivery.
func TestAntigravityGenerateTextIsolationAndCleanup(t *testing.T) {
	t.Parallel()

	// Arrange an agents_dir containing unrelated pre-existing definitions (including another titlegen file).
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, "agents")
	logsDir := filepath.Join(dir, "acp-logs")
	require.NoError(t, os.MkdirAll(agentsDir, 0o700))
	unrelatedFile := filepath.Join(agentsDir, "custom-user-agent.md")
	otherTitlegenFile := filepath.Join(agentsDir, "subfleet-titlegen-other-run.md")
	require.NoError(t, os.WriteFile(unrelatedFile, []byte("keep me"), 0o600))
	require.NoError(t, os.WriteFile(otherTitlegenFile, []byte("concurrent run"), 0o600))

	bin := fakeAntigravityTextGenPeer(t, dir)
	argsFile := filepath.Join(dir, "args.txt")
	envFile := filepath.Join(dir, "env.txt")
	agentCopyFile := filepath.Join(dir, "agent-copy.md")
	logPathFile := filepath.Join(dir, "log-path.txt")
	transcriptFile := filepath.Join(dir, "transcript.jsonl")

	rawSettings, err := json.Marshal(backendSettings{
		AgentsDir:         agentsDir,
		StartupRetry:      defaultStartupRetry(),
		VerificationRetry: defaultVerificationRetry(),
	})
	require.NoError(t, err)

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(logsDir),
	}, "test")

	// Act by executing an isolated one-shot Antigravity generation.
	got, err := svc.GenerateText(t.Context(), textgenuc.Request{
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Antigravity,
			Bin:       bin,
			ExtraArgs: []string{"--custom-flag", "value"},
			Env: map[string]string{
				"PEER_MODE":       "ok",
				"AGENTS_DIR":      agentsDir,
				"ARGS_FILE":       argsFile,
				"ENV_FILE":        envFile,
				"AGENT_COPY_FILE": agentCopyFile,
				"LOG_PATH_FILE":   logPathFile,
				"TRANSCRIPT_FILE": transcriptFile,
			},
			Settings: rawSettings,
		},
		Model:        mo.Some("m1"),
		Thinking:     mo.Some("low"),
		SystemPrompt: "Write a concise title.",
		Prompt:       "User prompt text.",
	})

	// Assert returned title, exact isolated argv, tools:[] definition, and targeted cleanup.
	require.NoError(t, err)
	assert.Equal(t, "Fix login redirect loop", got)

	rawArgs, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	args := strings.Split(strings.TrimSuffix(string(rawArgs), "\n"), "\n")
	rawLogPath, err := os.ReadFile(logPathFile)
	require.NoError(t, err)
	logPath := string(rawLogPath)
	require.NotEmpty(t, logPath)
	require.True(t, strings.HasPrefix(logPath, logsDir+string(filepath.Separator)))

	require.GreaterOrEqual(t, len(args), 8)
	assert.Equal(t, "acp", args[0])
	assert.Equal(t, "--disable-telemetry", args[1])
	assert.Equal(t, "--log-file", args[2])
	assert.Equal(t, logPath, args[3])
	assert.Equal(t, "--agent", args[4])
	assert.True(t, strings.HasPrefix(args[5], "subfleet-titlegen-"))
	assert.Equal(t, []string{"--custom-flag", "value"}, args[6:])
	assert.NotContains(t, args, "--dangerously-skip-permissions")

	agentContent, err := os.ReadFile(agentCopyFile)
	require.NoError(t, err)
	assert.Contains(t, string(agentContent), "name: "+args[5])
	assert.Contains(t, string(agentContent), "tools: []")

	rawEnv, err := os.ReadFile(envFile)
	require.NoError(t, err)
	assert.Contains(t, string(rawEnv), "AUTO_UPDATE=true\n")

	rawTranscript, err := os.ReadFile(transcriptFile)
	require.NoError(t, err)
	transcript := string(rawTranscript)
	assert.Contains(t, transcript, `"mcpServers":[]`)
	assert.Contains(t, transcript, `"_meta":{"antigravity":{"systemPrompt":{"append":"Write a concise title."}}}`)
	assert.Contains(t, transcript, `"configId":"thinking_level","value":"low"`)

	// Assert ONLY the created ephemeral .md file and private log file were removed.
	assert.NoFileExists(t, filepath.Join(agentsDir, args[5]+".md"))
	assert.NoFileExists(t, logPath)
	assert.FileExists(t, unrelatedFile)
	assert.FileExists(t, otherTitlegenFile)
}

// TestAntigravityGenerateTextOutcomeClassification verifies in-band quota and verification notices fail
// as CommandError (with log enrichment before log cleanup) instead of returning as generated text.
func TestAntigravityGenerateTextOutcomeClassification(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		mode           string
		wantErrContain []string
	}{
		{
			name:           "quota exhaustion notice classified as CommandError",
			mode:           "quota",
			wantErrContain: []string{"Individual quota reached"},
		},
		{
			name:           "usage_update inside split quota exhaustion notice still classified as CommandError",
			mode:           "quota-split-usage",
			wantErrContain: []string{"Individual quota reached"},
		},
		{
			name: "verification required enriched from private log before cleanup",
			mode: "verification",
			wantErrContain: []string{
				"Verification Required",
				"Verification URL: https://verify.example.test/check",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a fake Antigravity peer emitting an in-band failure notice with stopReason end_turn.
			dir := t.TempDir()
			agentsDir := filepath.Join(dir, "agents")
			logsDir := filepath.Join(dir, "acp-logs")
			bin := fakeAntigravityTextGenPeer(t, dir)
			logPathFile := filepath.Join(dir, "log-path.txt")

			rawSettings, err := json.Marshal(backendSettings{
				AgentsDir:         agentsDir,
				StartupRetry:      defaultStartupRetry(),
				VerificationRetry: defaultVerificationRetry(),
			})
			require.NoError(t, err)

			svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
				driver.Antigravity: Registration(logsDir),
			}, "test")

			// Act by running one-shot generation against the failing peer.
			got, err := svc.GenerateText(t.Context(), textgenuc.Request{
				Backend: policy.Backend{
					Driver:    driver.ACP,
					Profile:   driver.Antigravity,
					Bin:       bin,
					ExtraArgs: nil,
					Env: map[string]string{
						"PEER_MODE":     tc.mode,
						"LOG_PATH_FILE": logPathFile,
					},
					Settings: rawSettings,
				},
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Prompt:       "prompt",
			})

			// Assert the notice is returned as a CommandError and the private log is still cleaned up.
			assert.Empty(t, got)
			require.Error(t, err)
			_, isCmdErr := errors.AsType[*domaintextgen.CommandError](err)
			require.True(t, isCmdErr, "expected *domaintextgen.CommandError, got %T: %v", err, err)
			for _, sub := range tc.wantErrContain {
				require.ErrorContains(t, err, sub)
			}
			rawLogPath, readErr := os.ReadFile(logPathFile)
			require.NoError(t, readErr)
			assert.NoFileExists(t, string(rawLogPath))
		})
	}
}

// TestAntigravityServiceCheckTextGenRejectsConflictingExtraArgs verifies acp.Service delegates launch
// eligibility checks to Antigravity for both CheckTextGen and GenerateText.
func TestAntigravityServiceCheckTextGenRejectsConflictingExtraArgs(t *testing.T) {
	t.Parallel()

	// Arrange an Antigravity backend configured with conflicting extra_args.
	dir := t.TempDir()
	rawSettings, err := json.Marshal(backendSettings{
		AgentsDir:         filepath.Join(dir, "agents"),
		StartupRetry:      defaultStartupRetry(),
		VerificationRetry: defaultVerificationRetry(),
	})
	require.NoError(t, err)
	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(filepath.Join(dir, "logs")),
	}, "test")
	backend := policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "nonexistent-bin",
		ExtraArgs: []string{"--dangerously-skip-permissions"},
		Env:       nil,
		Settings:  rawSettings,
	}

	// Act by checking eligibility and attempting generation.
	checkErr := svc.CheckTextGen(backend)
	_, genErr := svc.GenerateText(t.Context(), textgenuc.Request{
		Backend:      backend,
		Model:        mo.None[string](),
		Thinking:     mo.None[string](),
		SystemPrompt: "sys",
		Prompt:       "prompt",
	})

	// Assert both reject the conflicting flag before attempting process launch.
	require.ErrorContains(t, checkErr, "--dangerously-skip-permissions")
	require.ErrorContains(t, genErr, "--dangerously-skip-permissions")
}

// TestAntigravityGenerateTextEmptyModelCatalogFailsBeforePrompt verifies one-shot Antigravity honors
// SessionValidator readiness checks before applying options or sending session/prompt and cleans up artifacts.
func TestAntigravityGenerateTextEmptyModelCatalogFailsBeforePrompt(t *testing.T) {
	t.Parallel()

	// Arrange a fake Antigravity peer returning empty configOptions on session/new.
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, "agents")
	logsDir := filepath.Join(dir, "acp-logs")
	bin := fakeAntigravityTextGenPeer(t, dir)
	argsFile := filepath.Join(dir, "args.txt")
	logPathFile := filepath.Join(dir, "log-path.txt")
	transcriptFile := filepath.Join(dir, "transcript.jsonl")

	rawSettings, err := json.Marshal(backendSettings{
		AgentsDir:         agentsDir,
		StartupRetry:      defaultStartupRetry(),
		VerificationRetry: defaultVerificationRetry(),
	})
	require.NoError(t, err)

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(logsDir),
	}, "test")

	// Act by invoking one-shot generation with default model/thinking against the not-ready peer.
	got, err := svc.GenerateText(t.Context(), textgenuc.Request{
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Antigravity,
			Bin:       bin,
			ExtraArgs: nil,
			Env: map[string]string{
				"PEER_MODE":       "empty-catalog",
				"AGENTS_DIR":      agentsDir,
				"ARGS_FILE":       argsFile,
				"LOG_PATH_FILE":   logPathFile,
				"TRANSCRIPT_FILE": transcriptFile,
			},
			Settings: rawSettings,
		},
		Model:        mo.None[string](),
		Thinking:     mo.None[string](),
		SystemPrompt: "Write a concise title.",
		Prompt:       "User prompt text.",
	})

	// Assert startup readiness rejects the session before option/prompt RPCs and removes temporary artifacts.
	assert.Empty(t, got)
	require.Error(t, err)
	cmdErr, ok := errors.AsType[*domaintextgen.CommandError](err)
	require.True(t, ok, "expected *domaintextgen.CommandError, got %T: %v", err, err)
	require.ErrorContains(t, err, errEmptyModelCatalog.Error())
	assert.Contains(t, cmdErr.Diagnostic, errEmptyModelCatalog.Error())

	rawTranscript, readErr := os.ReadFile(transcriptFile)
	require.NoError(t, readErr)
	transcript := string(rawTranscript)
	assert.Contains(t, transcript, `"method":"session/new"`)
	assert.NotContains(t, transcript, `"method":"session/set_config_option"`)
	assert.NotContains(t, transcript, `"method":"session/prompt"`)

	rawArgs, readErr := os.ReadFile(argsFile)
	require.NoError(t, readErr)
	args := strings.Split(strings.TrimSuffix(string(rawArgs), "\n"), "\n")
	require.GreaterOrEqual(t, len(args), 6)
	assert.NoFileExists(t, filepath.Join(agentsDir, args[5]+".md"))

	rawLogPath, readErr := os.ReadFile(logPathFile)
	require.NoError(t, readErr)
	assert.NoFileExists(t, string(rawLogPath))
}

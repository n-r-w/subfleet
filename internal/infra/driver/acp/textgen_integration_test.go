//go:build integration

package acp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// fakeTextGenACPPeer installs a programmable shell ACP peer whose behavior is selected by PEER_MODE.
func fakeTextGenACPPeer(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "fake-acp-textgen")
	cancelStop := submission.StopReasonCancelled
	script := `#!/bin/sh
if [ -n "${CAPTURE_ENV:-}" ]; then
  printf 'PWD=%s\nDIR_ENTRIES=%s\nDEFAULT_ENV=%s\nOVERRIDE_ENV=%s\nSESSION_ENV=%s\nPROOF_ENV=%s\n' \
    "$PWD" "$(/bin/ls -A | /usr/bin/wc -l | /usr/bin/tr -d ' ')" \
    "${PROFILE_DEFAULT:-}" "${BACKEND_OVERRIDE:-}" \
    "${SUBFLEET_SESSION_ID:-}" "${SUBFLEET_MANAGED_PROOF:-}" > "$CAPTURE_ENV"
fi
if [ -n "${PID_FILE:-}" ]; then
  printf '%s' "$$" > "$PID_FILE"
fi
if [ "${PEER_MODE:-}" = "rpc-error-stderr" ] || [ "${PEER_MODE:-}" = "max-tokens-stderr" ]; then
  printf 'Startup warning\n' >&2
fi
emit_chunk() {
  printf '%s%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-tg",' \
    '"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"' \
    "$1"'"}}}}'
}
emit_thought() {
  printf '%s%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-tg",' \
    '"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"' \
    "$1"'"}}}}'
}
emit_usage() {
  printf '%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-tg",' \
    '"update":{"sessionUpdate":"usage_update","used":128,"size":4096}}}'
}
opts_initial='[{"id":"model","category":"model","currentValue":"default"},'
opts_initial="$opts_initial"'{"id":"thought","category":"thought_level","currentValue":"medium"}]'
opts_updated='[{"id":"model","category":"model","currentValue":"fast"},'
opts_updated="$opts_updated"'{"id":"thought","category":"thought_level","currentValue":"low"}]'
while IFS= read -r line; do
  if [ -n "${TRANSCRIPT_FILE:-}" ]; then
    printf '%s\n' "$line" >> "$TRANSCRIPT_FILE"
  fi
  id=$(printf '%s\n' "$line" | /bin/sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      if [ "$PEER_MODE" = "native-system-prompt" ]; then
        printf '%s%s\n' \
          '{"jsonrpc":"2.0","id":'"$id"',"result":{"protocolVersion":1,' \
          '"agentCapabilities":{"sessionCapabilities":{"systemPrompt":{}}}}}'
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n' "$id"
      fi
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-tg","configOptions":%s}}\n' \
        "$id" "$opts_initial"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":%s}}\n' "$id" "$opts_updated"
      ;;
    *'"method":"session/prompt"'*)
      case "$PEER_MODE" in
        ok|native-system-prompt)
          emit_chunk "  Hello "
          emit_chunk "title  "
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        usage-between-chunks)
          emit_chunk "  Hello "
          emit_usage
          emit_chunk "title  "
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        oversized-thought)
          chunk=$(/usr/bin/printf '%04096d' 0)
          i=0
          while [ "$i" -lt 20 ]; do
            emit_thought "$chunk"
            i=$((i + 1))
          done
          emit_chunk "  Hello title  "
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        request-permission)
          printf '%s%s%s\n' \
            '{"jsonrpc":"2.0","id":9001,"method":"session/request_permission","params":' \
            '{"sessionId":"sess-tg","toolCall":{"toolCallId":"tc-1","title":"run_command","kind":"execute"},' \
            '"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}'
          IFS= read -r reply
          if [ -n "${REPLY_FILE:-}" ]; then
            printf '%s\n' "$reply" > "$REPLY_FILE"
          fi
          printf 'permission refused by peer\n' >&2
          exit 0
          ;;
        client-rpc)
          printf '{"jsonrpc":"2.0","id":9002,"method":"fs/read_text_file","params":{"path":"/etc/hosts"}}\n'
          IFS= read -r reply
          if [ -n "${REPLY_FILE:-}" ]; then
            printf '%s\n' "$reply" > "$REPLY_FILE"
          fi
          printf 'client rpc denied\n' >&2
          exit 0
          ;;
        tool-call)
          printf '%s%s\n' \
            '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-tg",' \
            '"update":{"sessionUpdate":"tool_call","toolCallId":"tc-2","title":"read_file","kind":"read"}}}'
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        tool-call-update)
          printf '%s%s\n' \
            '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-tg",' \
            '"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-3","status":"completed"}}}'
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        max-tokens|max-tokens-stderr)
          emit_chunk "truncated"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"max_tokens"}}\n' "$id"
          ;;
        canceled-stop)
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"` + cancelStop + `"}}\n' "$id"
          ;;
        refusal-stop)
          emit_chunk "cannot comply"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"refusal"}}\n' "$id"
          ;;
        rpc-error|rpc-error-stderr)
          printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"upstream model failed"}}\n' "$id"
          ;;
        premature-exit)
          printf 'fatal peer crash\n' >&2
          exit 7
          ;;
        oversized)
          chunk=$(/usr/bin/printf '%04096d' 0)
          i=0
          while [ "$i" -lt 20 ]; do
            emit_chunk "$chunk"
            i=$((i + 1))
          done
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        cancel-wait)
          if [ -n "${READY_FILE:-}" ]; then
            printf 'ready' > "$READY_FILE"
          fi
          while IFS= read -r cancel_line; do
            if [ -n "${TRANSCRIPT_FILE:-}" ]; then
              printf '%s\n' "$cancel_line" >> "$TRANSCRIPT_FILE"
            fi
            case "$cancel_line" in
              *'"method":"session/cancel"'*)
                if [ -n "${CANCEL_SEEN_FILE:-}" ]; then
                  printf 'canceled' > "$CANCEL_SEEN_FILE"
                fi
                exit 0
                ;;
            esac
          done
          ;;
      esac
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))
	return bin
}

// TestGenerateTextIsolatedProtocol verifies headless capabilities, empty mcpServers, system prompt delivery,
// option application, isolated empty temp directory, and environment merging.
func TestGenerateTextIsolatedProtocol(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"ok", "native-system-prompt", "usage-between-chunks", "oversized-thought"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			// Arrange an isolated fake ACP peer capturing its environment and JSON-RPC transcript.
			dir := t.TempDir()
			bin := fakeTextGenACPPeer(t, dir)
			envFile := filepath.Join(dir, "env.txt")
			transcriptFile := filepath.Join(dir, "transcript.jsonl")

			svc := New(map[driver.ProfileKind]ProfileRegistration{
				driver.Generic: {
					Label: "test-generic",
					DefaultEnv: map[string]string{
						"PROFILE_DEFAULT":  "from-profile",
						"BACKEND_OVERRIDE": "default-val",
					},
					Profile: newBaselineMockProfile(t),
				},
			}, "test-version")

			req := textgenuc.Request{
				Backend: policy.Backend{
					Driver:    driver.ACP,
					Profile:   driver.Generic,
					Bin:       bin,
					ExtraArgs: nil,
					Env: map[string]string{
						"PEER_MODE":        mode,
						"CAPTURE_ENV":      envFile,
						"TRANSCRIPT_FILE":  transcriptFile,
						"BACKEND_OVERRIDE": "backend-val",
					},
					Settings: nil,
				},
				Model:        mo.Some("fast"),
				Thinking:     mo.Some("low"),
				SystemPrompt: "Return one short title.",
				Prompt:       "Summarize this task.",
			}

			if mode == "ok" {
				// Act by generating twice with the same backend settings.
				epoch, err := svc.OpenShadow(t.Context(), req)
				require.NoError(t, err)
				_, err = epoch.Generate(t.Context(), req.Prompt)
				require.NoError(t, err)
				reply, err := epoch.Generate(t.Context(), "delta")
				epoch.Close()
				// Assert each independent session receives the fixed instructions.
				require.NoError(t, err)
				require.Equal(t, "Hello title", reply)
				data, err := os.ReadFile(transcriptFile)
				require.NoError(t, err)
				require.Equal(t, 2, strings.Count(string(data), `"method":"session/new"`))
				require.Equal(t, 2, strings.Count(string(data), req.SystemPrompt))
				require.Contains(t, string(data), `"text":"Return one short title.\n\ndelta"`)
				return
			}

			// Act by running one-shot ACP text generation.
			got, err := svc.GenerateText(t.Context(), req)

			// Assert output is trimmed and the protocol obeyed strict one-shot isolation.
			require.NoError(t, err)
			assert.Equal(t, "Hello title", got)

			envData, err := os.ReadFile(envFile)
			require.NoError(t, err)
			envText := string(envData)
			assert.Contains(t, envText, "DIR_ENTRIES=0\n")
			assert.Contains(t, envText, "DEFAULT_ENV=from-profile\n")
			assert.Contains(t, envText, "OVERRIDE_ENV=backend-val\n")
			assert.Contains(t, envText, "SESSION_ENV=\n")
			assert.Contains(t, envText, "PROOF_ENV=\n")
			pwdLine, _, _ := strings.Cut(envText, "\n")
			tempWorkdir := strings.TrimPrefix(pwdLine, "PWD=")
			require.NotEmpty(t, tempWorkdir)
			assert.NotEqual(t, dir, tempWorkdir)
			assert.NoDirExists(t, tempWorkdir)

			rawTranscript, err := os.ReadFile(transcriptFile)
			require.NoError(t, err)
			transcript := string(rawTranscript)
			const headlessCaps = `"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}`
			assert.Contains(t, transcript, headlessCaps)
			assert.Contains(t, transcript, `"mcpServers":[]`)
			assert.Contains(t, transcript, `"configId":"model","value":"fast"`)
			assert.Contains(t, transcript, `"configId":"thought","value":"low"`)
			if mode == "native-system-prompt" {
				const wantSys = `"systemPrompt":{"mode":"append","content":[{"type":"text","text":"Return one short title."}]}`
				assert.Contains(t, transcript, wantSys)
				assert.Contains(t, transcript, `"prompt":[{"type":"text","text":"Summarize this task."}]`)
			} else {
				const wantPrompt = `"prompt":[{"type":"text","text":"Return one short title.\n\nSummarize this task."}]`
				assert.Contains(t, transcript, wantPrompt)
			}
		})
	}
}

// TestGenerateTextRefusesSideEffectsAndInvalidOutcomes verifies permission cancellation, client RPC rejection,
// tool_call notification aborts, output capping, and non-end_turn rejection.
func TestGenerateTextRefusesSideEffectsAndInvalidOutcomes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		mode           string
		wantReplySub   string
		wantErrContain string
		wantDiagnostic string
		wantStderr     string
	}{
		{
			name:           "permission request canceled and aborted",
			mode:           "request-permission",
			wantReplySub:   `"outcome":"` + requests.OutcomeCancelled + `"`,
			wantErrContain: "permission",
			wantDiagnostic: "",
			wantStderr:     "",
		},
		{
			name:           "client RPC receives -32601 and aborts",
			mode:           "client-rpc",
			wantReplySub:   `"code":-32601`,
			wantErrContain: "fs/read_text_file",
			wantDiagnostic: "",
			wantStderr:     "",
		},
		{
			name:           "tool_call notification aborts immediately",
			mode:           "tool-call",
			wantReplySub:   "",
			wantErrContain: "tool_call",
			wantDiagnostic: "",
			wantStderr:     "",
		},
		{
			name:           "tool_call_update notification aborts immediately",
			mode:           "tool-call-update",
			wantReplySub:   "",
			wantErrContain: "tool_call_update",
			wantDiagnostic: "",
			wantStderr:     "",
		},
		{
			name:           "max_tokens stopReason rejected with human-readable diagnostic",
			mode:           "max-tokens",
			wantReplySub:   "",
			wantErrContain: "max_tokens",
			wantDiagnostic: "model reached its output token limit before finishing",
			wantStderr:     "",
		},
		{
			name:           "max_tokens stopReason keeps human-readable diagnostic alongside startup stderr",
			mode:           "max-tokens-stderr",
			wantReplySub:   "",
			wantErrContain: "max_tokens",
			wantDiagnostic: "model reached its output token limit before finishing",
			wantStderr:     "Startup warning",
		},
		{
			name:           "canceled stopReason rejected with human-readable diagnostic",
			mode:           "canceled-stop",
			wantReplySub:   "",
			wantErrContain: submission.StopReasonCancelled,
			wantDiagnostic: "generation was canceled by the backend",
			wantStderr:     "",
		},
		{
			name:           "refusal stopReason rejected",
			mode:           "refusal-stop",
			wantReplySub:   "",
			wantErrContain: "cannot comply",
			wantDiagnostic: "cannot comply",
			wantStderr:     "",
		},
		{
			name:           "JSON-RPC prompt error exposes clean provider diagnostic",
			mode:           "rpc-error",
			wantReplySub:   "",
			wantErrContain: "upstream model failed",
			wantDiagnostic: "upstream model failed",
			wantStderr:     "",
		},
		{
			name:           "JSON-RPC prompt error keeps clean provider diagnostic alongside stderr",
			mode:           "rpc-error-stderr",
			wantReplySub:   "",
			wantErrContain: "upstream model failed",
			wantDiagnostic: "upstream model failed",
			wantStderr:     "Startup warning",
		},
		{
			name:           "premature subprocess exit preserves stderr",
			mode:           "premature-exit",
			wantReplySub:   "",
			wantErrContain: "fatal peer crash",
			wantDiagnostic: "",
			wantStderr:     "fatal peer crash",
		},
		{
			name:           "output exceeding 64 KiB aborts",
			mode:           "oversized",
			wantReplySub:   "",
			wantErrContain: "limit",
			wantDiagnostic: "",
			wantStderr:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a fake ACP peer running the selected failure mode.
			dir := t.TempDir()
			bin := fakeTextGenACPPeer(t, dir)
			replyFile := filepath.Join(dir, "reply.json")

			svc := New(map[driver.ProfileKind]ProfileRegistration{
				driver.Generic: {Label: "test-generic", DefaultEnv: nil, Profile: newBaselineMockProfile(t)},
			}, "test-version")

			// Act by running one-shot ACP generation against the misbehaving peer.
			_, err := svc.GenerateText(t.Context(), textgenuc.Request{
				Backend: policy.Backend{
					Driver:    driver.ACP,
					Profile:   driver.Generic,
					Bin:       bin,
					ExtraArgs: nil,
					Env: map[string]string{
						"PEER_MODE":  tc.mode,
						"REPLY_FILE": replyFile,
					},
					Settings: nil,
				},
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Prompt:       "prompt",
			})

			// Assert the run failed with a CommandError, expected provider diagnostic, and any refusal reply.
			require.Error(t, err)
			cmdErr, isCmdErr := errors.AsType[*domaintextgen.CommandError](err)
			require.True(t, isCmdErr, "expected *domaintextgen.CommandError, got %T: %v", err, err)
			require.ErrorContains(t, err, tc.wantErrContain)
			if tc.wantDiagnostic != "" {
				assert.Equal(t, tc.wantDiagnostic, cmdErr.Diagnostic)
				assert.NotContains(t, cmdErr.Diagnostic, "stopReason")
			}
			if tc.wantStderr != "" {
				assert.Equal(t, tc.wantStderr, cmdErr.Stderr)
			}
			if tc.wantReplySub != "" {
				replyBytes, readErr := os.ReadFile(replyFile)
				require.NoError(t, readErr)
				assert.Contains(t, string(replyBytes), tc.wantReplySub)
			}
		})
	}
}

// TestGenerateTextContextCancellationSendsCancelAndTearsDown verifies in-flight cancellation sends session/cancel
// and terminates the subprocess cleanly.
func TestGenerateTextContextCancellationSendsCancelAndTearsDown(t *testing.T) {
	t.Parallel()

	// Arrange a peer that signals readiness upon receiving session/prompt and waits for session/cancel.
	dir := t.TempDir()
	bin := fakeTextGenACPPeer(t, dir)
	readyFile := filepath.Join(dir, "ready")
	cancelFile := filepath.Join(dir, "cancel-seen")
	pidFile := filepath.Join(dir, "pid")

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {Label: "test-generic", DefaultEnv: nil, Profile: newBaselineMockProfile(t)},
	}, "test-version")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Act by launching GenerateText and canceling once the peer is awaiting prompt completion.
	errCh := make(chan error, 1)
	go func() {
		_, err := svc.GenerateText(ctx, textgenuc.Request{
			Backend: policy.Backend{
				Driver:    driver.ACP,
				Profile:   driver.Generic,
				Bin:       bin,
				ExtraArgs: nil,
				Env: map[string]string{
					"PEER_MODE":        "cancel-wait",
					"READY_FILE":       readyFile,
					"CANCEL_SEEN_FILE": cancelFile,
					"PID_FILE":         pidFile,
				},
				Settings: nil,
			},
			Model:        mo.None[string](),
			Thinking:     mo.None[string](),
			SystemPrompt: "sys",
			Prompt:       "prompt",
		})
		errCh <- err
	}()

	require.Eventually(t, func() bool {
		_, err := os.Stat(readyFile)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)
	cancel()

	// Assert cancellation returns context.Canceled, sends session/cancel, and reaps the subprocess.
	var genErr error
	select {
	case genErr = <-errCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for canceled GenerateText to return")
	}
	require.ErrorIs(t, genErr, context.Canceled)
	require.Eventually(t, func() bool {
		_, err := os.Stat(cancelFile)
		return err == nil
	}, 2*time.Second, 10*time.Millisecond)

	rawPID, err := os.ReadFile(pidFile)
	require.NoError(t, err)
	var pid int
	require.NoError(t, json.Unmarshal(rawPID, &pid))
	require.Eventually(t, func() bool {
		return syscall.Kill(pid, 0) != nil
	}, 2*time.Second, 10*time.Millisecond)
}

// TestGenerateTextLogsTeardownErrorWithoutAlteringOutcome verifies non-nil session teardown errors are logged
// with run context without turning a successful generation into an error or altering primary failure classification.
//
//nolint:paralleltest // Capture the process-wide logger.
func TestGenerateTextLogsTeardownErrorWithoutAlteringOutcome(t *testing.T) {
	// Arrange a captured slog warning buffer and a profile whose Session.Close returns a sentinel error.
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	dir := t.TempDir()
	bin := fakeTextGenACPPeer(t, dir)
	closeErr := errors.New("remove agent definition failed: permission denied")

	ctrl := gomock.NewController(t)
	profile := NewMockProfile(ctrl)
	profile.EXPECT().PrepareSession(gomock.Any()).DoAndReturn(func(LaunchContext) (Session, error) {
		sess := NewMockSession(ctrl)
		sess.EXPECT().LaunchArgs().Return(nil, nil)
		sess.EXPECT().BeforeTurn()
		sess.EXPECT().NewBlockFilter().Return(func(_ execution.OutputKind, text string) (string, bool) {
			return text, true
		}).AnyTimes()
		sess.EXPECT().ClassifyTurn(gomock.Any()).DoAndReturn(
			func(in submission.TurnInput) submission.TurnOutcome {
				return submission.StandardClassify(in)
			},
		)
		sess.EXPECT().Close().Return(closeErr)
		return sess, nil
	}).Times(2)
	profile.EXPECT().ClientCapabilities().Return(handshake.HeadlessCapabilities()).AnyTimes()
	profile.EXPECT().SupportsNativeInstructions(gomock.Any(), gomock.Any()).Return(false).AnyTimes()
	profile.EXPECT().SessionMeta(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	profile.EXPECT().NormalizeToolCall(gomock.Any()).DoAndReturn(
		func(in updates.ToolCallPayload) updates.ToolCallPayload { return in },
	).AnyTimes()
	profile.EXPECT().NormalizeToolResult(gomock.Any()).Return(updates.NormalizedToolResult{}).AnyTimes()

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {Label: "test-generic", DefaultEnv: nil, Profile: profile},
	}, "test-version")

	// Act on both a succeeding run and a primary RPC failure run.
	got, err := svc.GenerateText(t.Context(), textgenuc.Request{
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Generic,
			Bin:       bin,
			ExtraArgs: nil,
			Env:       map[string]string{"PEER_MODE": "ok"},
			Settings:  nil,
		},
		Model:        mo.None[string](),
		Thinking:     mo.None[string](),
		SystemPrompt: "sys",
		Prompt:       "prompt",
	})
	_, rpcErr := svc.GenerateText(t.Context(), textgenuc.Request{
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Generic,
			Bin:       bin,
			ExtraArgs: nil,
			Env:       map[string]string{"PEER_MODE": "rpc-error"},
			Settings:  nil,
		},
		Model:        mo.None[string](),
		Thinking:     mo.None[string](),
		SystemPrompt: "sys",
		Prompt:       "prompt",
	})

	// Assert both outcomes remain intact while teardown diagnostics are logged at warning level.
	require.NoError(t, err)
	assert.Equal(t, "Hello title", got)
	require.Error(t, rpcErr)
	cmdErr, ok := errors.AsType[*domaintextgen.CommandError](rpcErr)
	require.True(t, ok)
	assert.Equal(t, "upstream model failed", cmdErr.Diagnostic)
	logOutput := logs.String()
	assert.Contains(t, logOutput, logTextGenCloseSessFailed)
	assert.Contains(t, logOutput, closeErr.Error())
	assert.Equal(t, 2, strings.Count(logOutput, logTextGenCloseSessFailed))
}

//go:build integration

package antigravity

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestVerificationRequiredInTurnRetryLifecycle verifies transient Verification Required retries, log-offset updates,
// validation_url short-circuiting, retry exhaustion, prompt interrupt cancellation, and steering during backoff.
func TestVerificationRequiredInTurnRetryLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a fake agy ACP peer script that captures each prompt line and simulates scenarios via PEER_MODE.
	dir := t.TempDir()
	peerBin := filepath.Join(dir, "fake-agy-verify-retry")
	peerScript := `#!/bin/sh
log_file=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --log-file)
      log_file="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
prompt_count=0
write_transient_log() {
  printf '%s%s%s\n' \
    'E1217 12:40:08.207371 623 errorreport.go:271] agent executor error: generating and executing: ' \
    'transport error (PermissionDenied, HTTP 403): Verify your account to continue.: ' \
    'PERMISSION_DENIED (code 403): Verify your account to continue.' \
    >> "$log_file"
}
emit_text() {
  printf '%s%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":' \
    '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"' \
    "$1\"}}}}"
}
emit_tool() {
  printf '%s%s%s\n' \
    '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":' \
    '{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"Run mcp_subfleet_workflow_inspect",' \
    '"status":"completed","rawOutput":{"content":[{"type":"text","text":"not found"}],"isError":true}}}}'
}
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":'"$id"',"result":{"sessionId":"sess-1",' \
        '"configOptions":[{"id":"model","category":"model","currentValue":"m1"}]}}'
      ;;
    *'"method":"session/prompt"'*)
      prompt_count=$((prompt_count + 1))
      printf '%s\n' "$line" >> "$PROMPTS_FILE"
      case "$PEER_MODE" in
        recover-after-progress)
          if [ "$prompt_count" -eq 1 ]; then
            emit_text "step 1 done"
            emit_tool
            write_transient_log
            emit_text "⚠ Verification Required"
          else
            emit_text "step 2 done"
          fi
          ;;
        recover-before-progress)
          if [ "$prompt_count" -eq 1 ]; then
            write_transient_log
            emit_text "⚠ Verification Required"
          else
            emit_text "solved"
          fi
          ;;
        real-validation-url)
          printf '%s\n' \
            '{"error":"VALIDATION_REQUIRED","validation_url":"https://accounts.google.com/verify?t=1"}' \
            >> "$log_file"
          emit_text "⚠ Verification Required"
          ;;
        validation-url-on-second)
          if [ "$prompt_count" -eq 1 ]; then
            write_transient_log
            emit_text "⚠ Verification Required"
          else
            printf '%s\n' \
              '{"error":"VALIDATION_REQUIRED","validation_url":"https://accounts.google.com/verify?t=2"}' \
              >> "$log_file"
            emit_text "⚠ Verification Required"
          fi
          ;;
        always-transient)
          write_transient_log
          emit_text "⚠ Verification Required"
          ;;
        steer-during-backoff|steer-on-cancel)
          if [ "$prompt_count" -eq 1 ]; then
            write_transient_log
            emit_text "⚠ Verification Required"
          else
            if [ "$PEER_MODE" = steer-on-cancel ]; then
              IFS= read -r cancel_line || exit 0
              case "$cancel_line" in
                *'"method":"session/cancel"'*) ;;
                *) exit 1 ;;
              esac
            fi
            emit_text "steered answer"
          fi
          ;;
        poison-after-partial-text)
          if [ "$prompt_count" -eq 1 ]; then
            emit_text "step 1 partial"
            emit_tool
            write_transient_log
            emit_text "⚠ Verification Required"
          else
            printf 'ERROR Failed to rebuild agent: corrupted trajectory\n' >> "$log_file"
          fi
          ;;
        block-retry-write)
          write_transient_log
          emit_text "⚠ Verification Required"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          dd bs=1 count=1 of="$PROMPTS_FILE.partial" 2>/dev/null
          exec sleep 30
          ;;
        exit-during-backoff)
          write_transient_log
          emit_text "⚠ Verification Required"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          exit 1
          ;;
        transient-during-cancel-drain)
          emit_text "working"
          emit_tool
          while IFS= read -r cancel_line; do
            case "$cancel_line" in
              *'"method":"session/cancel"'*)
                write_transient_log
                emit_text "⚠ Verification Required"
                printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
                break
                ;;
            esac
          done
          continue
          ;;
      esac
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(peerBin, []byte(peerScript)))

	launch := func(
		t *testing.T,
		mode string,
		retry verificationRetrySettings,
	) (executionuc.AgentHandle, <-chan executionuc.DriverEvent, string) {
		t.Helper()
		promptsFile := filepath.Join(t.TempDir(), "prompts.jsonl")
		backendRaw, err := json.Marshal(backendSettings{
			AgentsDir:         filepath.Join(dir, "agents"),
			StartupRetry:      defaultStartupRetry(),
			VerificationRetry: retry,
		})
		require.NoError(t, err)
		snapBytes, err := json.Marshal(acp.LaunchSnapshot{
			Profile:    driver.Antigravity,
			Executable: peerBin,
			ExtraArgs:  nil,
			Env: map[string]string{
				"PEER_MODE":    mode,
				"PROMPTS_FILE": promptsFile,
			},
			Model:           "",
			Thinking:        "",
			Mode:            "",
			Instructions:    "",
			ManagedAgent:    "",
			BackendSettings: backendRaw,
			RoleSettings:    nil,
		})
		require.NoError(t, err)
		svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
			driver.Antigravity: Registration(filepath.Join(t.TempDir(), "acp-logs")),
		}, "test")
		events, turn := setupEvents(t, 71, nil)
		h, err := svc.Launch(t.Context(), executionuc.PreparedLaunch{
			Driver:           driver.ACP,
			HandlerID:        HandlerID,
			InstalledVersion: verifiedCLIVersion,
			Snapshot:         snapBytes,
			ManagedAgent:     "",
		}, executionuc.LaunchRequest{
			AttemptID:   71,
			ID:          "sess-verify-" + mode,
			PhysicalCWD: dir,
			Agent:       "worker",
			Depth:       1,
			Epoch:       1,
			BackendID:   "",

			SessionUsage: mo.None[execution.SessionUsage](),
		}, events)
		require.NoError(t, err)
		return h, turn, promptsFile
	}

	readPrompts := func(t *testing.T, path string) []string {
		t.Helper()
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	type collectedTurn struct {
		result execution.Settlement
		diags  []string
		kinds  []executionuc.DriverEventKind
		tools  []execution.Progress
	}

	startCollector := func(events <-chan executionuc.DriverEvent) <-chan collectedTurn {
		done := make(chan collectedTurn, 1)
		go func() {
			var out collectedTurn
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				out.kinds = append(out.kinds, ev.Kind)
				if prog, ok := ev.Progress.Get(); ok && ev.Kind == executionuc.Output {
					switch prog.Kind {
					case execution.Diagnostic:
						out.diags = append(out.diags, prog.Text)
					case execution.ToolCall, execution.ToolResult:
						out.tools = append(out.tools, prog)
					case execution.Text, execution.Thinking:
					}
				}
				if ev.Kind == executionuc.TurnSettled {
					out.result = ev.Result.MustGet()
					done <- out
					return
				}
			}
		}()
		return done
	}

	waitCollected := func(t *testing.T, ch <-chan collectedTurn) collectedTurn {
		t.Helper()
		select {
		case out := <-ch:
			return out
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for TurnSettled")
			return collectedTurn{}
		}
	}

	fastRetry := verificationRetrySettings{
		MaxAttempts:         3,
		InitialDelaySeconds: 0.01,
		Multiplier:          2,
	}

	t.Run("recovers after tool progress with continuation prompt and preserves prior text", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that emits text + tool output then transient Verification Required on attempt 1.
		h, events, promptsFile := launch(t, "recover-after-progress", fastRetry)
		defer func() { _ = h.Close() }()
		done := startCollector(events)

		// Act: submit a prompt and wait for final settlement.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "do full task",
			Frozen:    "",
			Context:   "",
		}, false))
		got := waitCollected(t, done)

		// Assert turn completed cleanly with combined answer, one retry diagnostic, and continuation prompt on attempt 2.
		require.NoError(t, got.result.Failure)
		require.False(t, got.result.Stopped)
		require.False(t, got.result.NonResumable)
		require.Equal(t, "step 1 done\nstep 2 done", got.result.Response)
		require.Len(t, got.tools, 2)
		require.Equal(t, execution.ToolCall, got.tools[0].Kind)
		require.Equal(t, execution.ToolResult, got.tools[1].Kind)
		for _, tool := range got.tools {
			require.Equal(t, "subfleet", tool.ToolServer)
			require.Equal(t, "workflow_inspect", tool.Tool)
		}
		require.Equal(t, got.tools[0].ToolID, got.tools[1].ToolID)
		require.True(t, got.tools[1].Failed)
		require.JSONEq(t, `{"content":[{"type":"text","text":"not found"}],"isError":true}`, got.tools[1].Text)
		require.Equal(t, "not found", got.tools[1].ToolOutput)
		require.Len(t, got.diags, 1)
		require.Contains(t, got.diags[0], "attempt 1/2")
		prompts := readPrompts(t, promptsFile)
		require.Len(t, prompts, 2)
		require.Contains(t, prompts[0], "do full task")
		require.Contains(t, prompts[1], continuePromptText)
		require.NotContains(t, prompts[1], "do full task")
	})

	t.Run("recovers before progress by resending original prompt", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that hits transient Verification Required before producing any progress.
		h, events, promptsFile := launch(t, "recover-before-progress", fastRetry)
		defer func() { _ = h.Close() }()
		done := startCollector(events)

		// Act: submit a prompt and wait for settlement.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "solve task",
			Frozen:    "",
			Context:   "",
		}, false))
		got := waitCollected(t, done)

		// Assert attempt 2 re-sent the original prompt and settled as completed.
		require.NoError(t, got.result.Failure)
		require.Equal(t, "solved", got.result.Response)
		require.Contains(t, got.kinds, executionuc.RetryInput)
		require.Len(t, got.diags, 1)
		prompts := readPrompts(t, promptsFile)
		require.Len(t, prompts, 2)
		require.Contains(t, prompts[0], "solve task")
		require.Contains(t, prompts[1], "solve task")
		require.NotContains(t, prompts[1], continuePromptText)
	})

	t.Run("does not retry when validation_url is present in log tail", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that logs VALIDATION_REQUIRED with a validation_url on attempt 1.
		h, events, promptsFile := launch(t, "real-validation-url", fastRetry)
		defer func() { _ = h.Close() }()
		done := startCollector(events)

		// Act: submit a prompt and wait for settlement.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "blocked task",
			Frozen:    "",
			Context:   "",
		}, false))
		got := waitCollected(t, done)

		// Assert no retry occurred and the verification URL is surfaced immediately.
		require.Error(t, got.result.Failure)
		require.Contains(t, got.result.Failure.Error(), "Verification URL: https://accounts.google.com/verify?t=1")
		require.False(t, got.result.NonResumable)
		require.Len(t, got.diags, 1)
		require.NotContains(t, got.diags[0], "retrying")
		require.Len(t, readPrompts(t, promptsFile), 1)
	})

	t.Run("stops retrying when validation_url appears on retry attempt", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer whose attempt 1 is transient and whose attempt 2 logs a real validation_url.
		h, events, promptsFile := launch(t, "validation-url-on-second", fastRetry)
		defer func() { _ = h.Close() }()
		done := startCollector(events)

		// Act: submit a prompt and wait for settlement.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "escalating block",
			Frozen:    "",
			Context:   "",
		}, false))
		got := waitCollected(t, done)

		// Assert attempt 2 read fresh log tail via updated logOffset, stopped retrying, and surfaced the URL.
		require.Error(t, got.result.Failure)
		require.Contains(t, got.result.Failure.Error(), "Verification URL: https://accounts.google.com/verify?t=2")
		require.Len(t, readPrompts(t, promptsFile), 2)
		require.Len(t, got.diags, 2)
		require.Contains(t, got.diags[0], "attempt 1/2")
		require.Contains(t, got.diags[1], "Verification URL: https://accounts.google.com/verify?t=2")
	})

	t.Run("exhausts retries and settles as resumable turn failure", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that always returns transient Verification Required without validation_url.
		h, events, promptsFile := launch(t, "always-transient", fastRetry)
		defer func() { _ = h.Close() }()
		done := startCollector(events)

		// Act: submit a prompt and wait for settlement after all attempts fail.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "persistent glitch",
			Frozen:    "",
			Context:   "",
		}, false))
		got := waitCollected(t, done)

		// Assert 3 prompts ran, 2 retry diagnostics plus terminal failure diagnostic emitted, and session stays resumable.
		require.Error(t, got.result.Failure)
		require.Contains(t, got.result.Failure.Error(), verificationRequiredNotice)
		require.False(t, got.result.NonResumable)
		require.Len(t, readPrompts(t, promptsFile), 3)
		require.Len(t, got.diags, 3)
		require.Contains(t, got.diags[0], "attempt 1/2")
		require.Contains(t, got.diags[1], "attempt 2/2")
		require.Contains(t, got.diags[2], verificationRequiredNotice)
	})

	for _, tc := range []struct {
		name   string
		denial error
	}{
		{name: "failed retry commit", denial: errors.New("commit failed")},
		{name: "retired generation at retry", denial: executionuc.ErrStaleHandle},
		{name: "interrupt while awaiting retry commit", denial: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a transient failure and withhold authorization at timer expiry.
			h, events, promptsFile := launch(t, "recover-before-progress", fastRetry)
			defer func() { _ = h.Close() }()
			barrier := make(chan executionuc.DriverEvent, 1)
			go func() {
				for ev := range events {
					if ev.Kind == executionuc.RetryInput || ev.Kind == executionuc.TurnSettled {
						barrier <- ev
						return
					}
					if ev.Ack != nil {
						ev.Ack <- nil
					}
				}
			}()

			// Act: deny the retry or interrupt before returning its ACK.
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			require.NoError(t, h.Submit(ctx, executionuc.Input{
				Trailing:  nil,
				AttemptID: 71,
				Images:    nil,
				Text:      "solve task",
				Frozen:    "",
				Context:   "",
			}, false))
			var retry executionuc.DriverEvent
			select {
			case retry = <-barrier:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			require.Equal(t, executionuc.RetryInput, retry.Kind)
			require.Equal(t, int64(71), retry.AttemptID)
			if tc.denial != nil {
				retry.Ack <- tc.denial
			}
			drained, err := h.Interrupt(ctx)
			if tc.denial == nil {
				retry.Ack <- nil
			}

			// Assert the peer received no retry and interruption drained a stopped turn, not transport loss.
			require.NoError(t, err)
			require.Len(t, drained, 1)
			require.Equal(t, executionuc.TurnSettled, drained[0].Kind)
			require.True(t, drained[0].Result.MustGet().Stopped)
			require.Len(t, readPrompts(t, promptsFile), 1)
		})
	}

	t.Run("interrupt unblocks a partial retry write and preserves the stop drain", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that stops reading after the first byte of a replay larger than the pipe.
		h, events, promptsFile := launch(t, "block-retry-write", fastRetry)
		defer func() { _ = h.Close() }()
		go func() {
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		require.NoError(t, h.Submit(ctx, executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      strings.Repeat("x", 256<<10),
			Frozen:    "",
			Context:   "",
		}, false))
		require.Eventually(t, func() bool {
			info, err := os.Stat(promptsFile + ".partial")
			return err == nil && info.Size() == 1
		}, 15*time.Second, 5*time.Millisecond)

		// Act: interrupt with the retry still blocked in the write.
		drained, err := h.Interrupt(ctx)

		// Assert observation survived and the peer received only one complete prompt.
		require.NoError(t, err)
		require.Len(t, drained, 1)
		require.Equal(t, executionuc.TurnSettled, drained[0].Kind)
		require.True(t, drained[0].Result.MustGet().Stopped)
		require.Len(t, readPrompts(t, promptsFile), 1)
	})

	t.Run("interrupt during long backoff wait cancels immediately as stopped", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer with a 10s retry delay so only non-blocking interrupt handling can finish promptly.
		longRetry := verificationRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 10,
			Multiplier:          2,
		}
		h, events, promptsFile := launch(t, "always-transient", longRetry)
		defer func() { _ = h.Close() }()

		retryScheduled := make(chan struct{})
		readerDone := make(chan struct{})
		go func() {
			defer close(readerDone)
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				if ev.Kind == executionuc.Output {
					if prog, ok := ev.Progress.Get(); ok &&
						prog.Kind == execution.Diagnostic &&
						strings.Contains(prog.Text, "attempt 1/2") {
						close(retryScheduled)
						return
					}
				}
			}
		}()

		// Act: submit prompt, wait for retry scheduling signal, then interrupt immediately.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "cancel me",
			Frozen:    "",
			Context:   "",
		}, false))
		select {
		case <-retryScheduled:
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for retry diagnostic")
		}
		<-readerDone

		start := time.Now()
		drained, err := h.Interrupt(t.Context())
		elapsed := time.Since(start)

		// Assert Interrupt returned immediately with a clean Stopped settlement and no second prompt was sent.
		require.NoError(t, err)
		require.Less(t, elapsed, 5*time.Second)
		require.Len(t, drained, 1)
		require.Equal(t, executionuc.TurnSettled, drained[0].Kind)
		require.True(t, drained[0].Result.MustGet().Stopped)
		require.NoError(t, drained[0].Result.MustGet().Failure)
		require.Len(t, readPrompts(t, promptsFile), 1)
	})

	for _, tc := range []struct {
		name     string
		shutdown bool
	}{
		{name: "Stop during backoff steering delivery drains the answer", shutdown: false},
		{name: "shutdown during backoff steering delivery unblocks without ACK", shutdown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a backoff replacement whose peer waits for session/cancel before answering.
			longRetry := verificationRetrySettings{
				MaxAttempts:         3,
				InitialDelaySeconds: 10,
				Multiplier:          2,
			}
			h, events, promptsFile := launch(t, "steer-on-cancel", longRetry)
			defer func() { _ = h.Close() }()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			nextEvent := func() executionuc.DriverEvent {
				t.Helper()
				select {
				case ev := <-events:
					require.NotEqual(t, executionuc.RetryInput, ev.Kind)
					return ev
				case <-ctx.Done():
					t.Fatal(ctx.Err())
					return executionuc.DriverEvent{}
				}
			}
			submitted := make(chan error, 1)
			go func() {
				submitted <- h.Submit(ctx, executionuc.Input{
					Trailing:  nil,
					AttemptID: 71,
					Images:    nil,
					Text:      "initial",
					Frozen:    "",
					Context:   "",
				}, false)
			}()
			for {
				ev := nextEvent()
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				if prog, ok := ev.Progress.Get(); ok && prog.Kind == execution.Diagnostic {
					break
				}
			}
			require.NoError(t, <-submitted)

			submitCtx, stop := context.WithCancel(ctx)
			defer stop()
			go func() {
				submitted <- h.Submit(submitCtx, executionuc.Input{
					Trailing:  nil,
					AttemptID: 82,
					Images:    nil,
					Text:      "replace",
					Frozen:    "",
					Context:   "",
				}, false)
			}()
			for _, kind := range []executionuc.DriverEventKind{executionuc.InputSent, executionuc.SteeringQueued} {
				ev := nextEvent()
				require.Equal(t, kind, ev.Kind)
				ev.Ack <- nil
			}
			delivered := nextEvent()
			require.Equal(t, executionuc.SteeringDelivered, delivered.Kind)
			require.Equal(t, int64(82), delivered.AttemptID)

			if tc.shutdown {
				// Act: close the handle while delivery is still waiting for its decision.
				require.NoError(t, h.Close())

				// Assert the handle lifetime unblocked the submission without a decision or timeout.
				require.ErrorIs(t, <-submitted, context.Canceled)
				require.NoError(t, submitCtx.Err())
				return
			}

			// Act: cancel the submission between committing delivery and returning its ACK.
			stop()
			delivered.Ack <- nil
			submitErr := <-submitted
			drained, err := h.Interrupt(ctx)

			// Assert one completed settlement without a usage update, a duplicate write or a retry.
			require.NoError(t, err)
			var results []execution.Settlement
			for _, ev := range drained {
				if ev.Kind == executionuc.TurnSettled {
					results = append(results, ev.Result.MustGet())
				}
			}
			require.Len(t, results, 1)
			require.False(t, results[0].Stopped)
			require.NoError(t, results[0].Failure)
			require.Equal(t, "steered answer", results[0].Response)
			require.NoError(t, submitErr)
			prompts := readPrompts(t, promptsFile)
			require.Len(t, prompts, 2)
			require.Contains(t, prompts[1], "replace")
		})
	}

	t.Run("steering during long backoff wait replaces pending retry immediately", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer with a 10s retry delay where steering arrives during the backoff wait.
		longRetry := verificationRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 10,
			Multiplier:          2,
		}
		h, events, promptsFile := launch(t, "steer-during-backoff", longRetry)
		defer func() { _ = h.Close() }()

		retryScheduled := make(chan struct{})
		settledCh := make(chan execution.Settlement, 1)
		kindsCh := make(chan []executionuc.DriverEventKind, 1)
		go func() {
			var kinds []executionuc.DriverEventKind
			signaled := false
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				kinds = append(kinds, ev.Kind)
				if !signaled && ev.Kind == executionuc.Output {
					if prog, ok := ev.Progress.Get(); ok &&
						prog.Kind == execution.Diagnostic &&
						strings.Contains(prog.Text, "attempt 1/2") {
						signaled = true
						close(retryScheduled)
					}
				}
				if ev.Kind == executionuc.TurnSettled {
					settledCh <- ev.Result.MustGet()
					kindsCh <- kinds
					return
				}
			}
		}()

		// Act: submit prompt, wait for retry diagnostic, then steer immediately.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "initial",
			Frozen:    "",
			Context:   "",
		}, false))
		select {
		case <-retryScheduled:
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for retry diagnostic")
		}

		start := time.Now()
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steered prompt",
			Frozen:    "",
			Context:   "",
		}, false))

		var res execution.Settlement
		select {
		case res = <-settledCh:
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for steered settlement")
		}
		elapsed := time.Since(start)
		kinds := <-kindsCh

		// Assert steering preempted the 10s timer, emitted SteeringQueued+SteeringDelivered, and sent steered prompt.
		require.Less(t, elapsed, 5*time.Second)
		require.NoError(t, res.Failure)
		require.Equal(t, "steered answer", res.Response)
		require.Contains(t, kinds, executionuc.SteeringQueued)
		require.Contains(t, kinds, executionuc.SteeringDelivered)
		prompts := readPrompts(t, promptsFile)
		require.Len(t, prompts, 2)
		require.Contains(t, prompts[0], "initial")
		require.Contains(t, prompts[1], "steered prompt")
		require.NotContains(t, prompts[1], continuePromptText)
	})

	t.Run("silent poisoned retry after partial text fails as NonResumable", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that emits text on Attempt 1, fails transiently, then writes a poison log with empty output.
		h, events, promptsFile := launch(t, "poison-after-partial-text", fastRetry)
		defer func() { _ = h.Close() }()
		done := startCollector(events)

		// Act: submit prompt and wait for settlement after Attempt 2 completes with empty output and poisoned log.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "do work",
			Frozen:    "",
			Context:   "",
		}, false))
		got := waitCollected(t, done)

		// Assert Attempt 2 did not settle as Completed with Attempt 1 text and marked the session NonResumable.
		require.Error(t, got.result.Failure)
		require.True(t, got.result.NonResumable)
		require.Contains(t, got.result.Failure.Error(), "Failed to rebuild agent")
		require.Empty(t, got.result.Response)
		require.Len(t, readPrompts(t, promptsFile), 2)
	})

	t.Run("process exit during long backoff reports exit immediately", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer with a 10s retry delay that exits right after returning transient Verification Required.
		longRetry := verificationRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 10,
			Multiplier:          2,
		}
		h, events, _ := launch(t, "exit-during-backoff", longRetry)
		defer func() { _ = h.Close() }()

		exitCh := make(chan executionuc.DriverEvent, 1)
		go func() {
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				if ev.Kind == executionuc.ProcessExit || ev.Kind == executionuc.ObservationLost {
					exitCh <- ev
					return
				}
			}
		}()

		// Act: submit prompt and measure time until process exit is reported.
		start := time.Now()
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "crash during wait",
			Frozen:    "",
			Context:   "",
		}, false))

		// Assert ProcessExit arrived promptly without waiting for the 10s retry timer.
		select {
		case ev := <-exitCh:
			require.Equal(t, executionuc.ProcessExit, ev.Kind)
			require.Less(t, time.Since(start), 5*time.Second)
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for ProcessExit during backoff")
		}
	})

	t.Run("interrupt drain suppresses retry when peer returns transient failure", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that waits for session/cancel and replies with transient Verification Required instead of canceled.
		h, events, promptsFile := launch(t, "transient-during-cancel-drain", fastRetry)
		defer func() { _ = h.Close() }()

		toolSeen := make(chan struct{})
		readerDone := make(chan struct{})
		go func() {
			defer close(readerDone)
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				if ev.Kind == executionuc.Output {
					if prog, ok := ev.Progress.Get(); ok && prog.Kind == execution.ToolCall {
						close(toolSeen)
						return
					}
				}
			}
		}()

		// Act: wait until Attempt 1 is active on the peer, then interrupt.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "interrupt me",
			Frozen:    "",
			Context:   "",
		}, false))
		select {
		case <-toolSeen:
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for active tool progress")
		}
		<-readerDone

		drained, err := h.Interrupt(t.Context())

		// Assert draining settled the turn immediately without arming a retry or sending a second prompt.
		require.NoError(t, err)
		require.Len(t, readPrompts(t, promptsFile), 1)
		var settled *execution.Settlement
		for _, ev := range drained {
			if ev.Kind == executionuc.TurnSettled {
				res := ev.Result.MustGet()
				settled = &res
			}
		}
		require.NotNil(t, settled)
		require.Error(t, settled.Failure)
		require.Contains(t, settled.Failure.Error(), verificationRequiredNotice)
	})
}

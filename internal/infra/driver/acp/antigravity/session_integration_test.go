//go:build integration

package antigravity

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// setupEvents handles setup barriers from Launch onward and forwards the ordered turn stream to each case.
func setupEvents(
	t *testing.T, attemptID int64, prepare func() error,
) (chan<- executionuc.DriverEvent, <-chan executionuc.DriverEvent) {
	t.Helper()
	ctx := t.Context()
	events := make(chan executionuc.DriverEvent)
	turn := make(chan executionuc.DriverEvent, 32)
	go func() {
		defer close(turn)
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-events:
				if ev.Kind != executionuc.PrepareEffect {
					turn <- ev
					continue
				}
				if ev.AttemptID != attemptID {
					t.Errorf("setup attempt: got %d, want %d", ev.AttemptID, attemptID)
				}
				var err error
				if prepare != nil {
					err = prepare()
				}
				ev.Ack <- err
			}
		}
	}()
	return events, turn
}

// TestOpenNewSessionStartupRetryLifecycle verifies Antigravity's per-launch session retries transient model catalog
// TLS timeouts, cancels waits on context timeout, skips retries when MaxAttempts == 1 or unrecognized, and emits
// BackendSessionBound once after ApplyOptions succeeds.
func TestOpenNewSessionStartupRetryLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a reusable fake agy ACP script controlled by PEER_MODE:
	// - "recover": 1st session/new writes a loadCodeAssist TLS timeout to --log-file and omits model; 2nd succeeds.
	// - "missing-model": every session/new omits model without writing a catalog timeout log line.
	// - "always-timeout": every session/new writes a loadCodeAssist TLS timeout and omits model.
	// - "timeout-once": 1st session/new logs a catalog timeout and omits model; 2nd omits model without logging.
	dir := t.TempDir()
	peerBin := filepath.Join(dir, "fake-agy-startup")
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
new_count=0
model_opts='[{"id":"model","category":"model","currentValue":"m1"}]'
mode_opts='[{"id":"mode","category":"mode","currentValue":"default"}]'
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":'"$id"',"result":{"protocolVersion":1,' \
        '"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}}'
      ;;
    *'"method":"session/resume"'*)
      new_count=$((new_count + 1))
      if [ -n "${NEW_COUNT_FILE:-}" ]; then
        printf '%s' "$new_count" > "$NEW_COUNT_FILE"
      fi
      if [ "$PEER_MODE" = "resume-recover" ] && [ "$new_count" -ge 2 ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-saved","configOptions":%s}}\n' \
          "$id" "$model_opts"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-saved","configOptions":%s}}\n' \
          "$id" "$mode_opts"
      fi
      ;;
    *'"method":"session/new"'*)
      new_count=$((new_count + 1))
      if [ -n "${NEW_COUNT_FILE:-}" ]; then
        printf '%s' "$new_count" > "$NEW_COUNT_FILE"
      fi
      if { [ "$PEER_MODE" = "recover" ] || [ "$PEER_MODE" = "default-recover" ]; } && [ "$new_count" -ge 2 ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-%s","configOptions":%s}}\n' \
          "$id" "$new_count" "$model_opts"
      else
        if [ "$PEER_MODE" = "recover" ] || [ "$PEER_MODE" = "always-timeout" ] || \
           ( [ "$PEER_MODE" = "timeout-once" ] && [ "$new_count" -eq 1 ] ); then
          printf 'ERROR POST :loadCodeAssist failed: net/http: TLS handshake timeout\n' >> "$log_file"
        fi
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-%s","configOptions":%s}}\n' \
          "$id" "$new_count" "$mode_opts"
      fi
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":[]}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(peerBin, []byte(peerScript)))

	encodeBackendSettings := func(t *testing.T, retry startupRetrySettings) []byte {
		t.Helper()
		raw, err := json.Marshal(backendSettings{
			AgentsDir:         filepath.Join(dir, "agents"),
			StartupRetry:      retry,
			VerificationRetry: defaultVerificationRetry(),
		})
		require.NoError(t, err)
		return raw
	}

	preparePeerModel := func(t *testing.T, mode, model string, retry startupRetrySettings, countFile string) (
		*acp.Service, executionuc.PreparedLaunch,
	) {
		t.Helper()
		snapBytes, err := json.Marshal(acp.LaunchSnapshot{
			Profile:         driver.Antigravity,
			Executable:      peerBin,
			ExtraArgs:       nil,
			Env:             map[string]string{"PEER_MODE": mode, "NEW_COUNT_FILE": countFile},
			Model:           model,
			Thinking:        "",
			Mode:            "",
			Instructions:    "",
			ManagedAgent:    "",
			BackendSettings: encodeBackendSettings(t, retry),
			RoleSettings:    nil,
		})
		require.NoError(t, err)
		svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
			driver.Antigravity: Registration(filepath.Join(t.TempDir(), "acp-logs")),
		}, "test")
		return svc, executionuc.PreparedLaunch{
			Driver:           driver.ACP,
			HandlerID:        HandlerID,
			InstalledVersion: verifiedCLIVersion,
			Snapshot:         snapBytes,
			ManagedAgent:     "",
		}
	}
	preparePeer := func(t *testing.T, mode string, retry startupRetrySettings, countFile string) (
		*acp.Service, executionuc.PreparedLaunch,
	) {
		t.Helper()
		return preparePeerModel(t, mode, "m1", retry, countFile)
	}

	launchWithPeer := func(
		t *testing.T,
		mode string,
		retry startupRetrySettings,
		countFile string,
		prepare func() error,
	) (executionuc.AgentHandle, <-chan executionuc.DriverEvent) {
		t.Helper()
		svc, prepared := preparePeer(t, mode, retry, countFile)
		events, turn := setupEvents(t, 71, prepare)
		h, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
			AttemptID:   71,
			ID:          "sess-startup",
			PhysicalCWD: dir,
			Agent:       "worker",
			Depth:       1,
			Epoch:       1,
			BackendID:   "",
			Observation: "",
		}, events)
		require.NoError(t, err)
		return h, turn
	}

	t.Run("recovers on second attempt and emits BackendBound once after ApplyOptions", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer whose first session/new hits a catalog TLS timeout and whose second succeeds.
		h, events := launchWithPeer(t, "recover", startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, "", nil)
		defer func() { _ = h.Close() }()

		boundCh := make(chan string, 4)
		settled := make(chan struct{})
		doneReader := make(chan struct{})
		go func() {
			defer close(doneReader)
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				switch ev.Kind {
				case executionuc.BackendSessionBound:
					boundCh <- ev.BackendID.MustGet()
				case executionuc.TurnSettled:
					close(settled)
					return
				case executionuc.ContextUsageUpdated, executionuc.BackgroundProgressChanged,
					executionuc.CapabilitiesChanged, executionuc.PrepareEffect,
					executionuc.DispatchEffect,
					executionuc.TurnEffect,
					executionuc.RetryInput,
					executionuc.StopInterruptIntent,
					executionuc.LaunchBound,
					executionuc.RuntimeBound,
					executionuc.CheckpointSaved,
					executionuc.InputSent,
					executionuc.GuidedInputSent,
					executionuc.InterruptIntent,
					executionuc.TurnAccepted,
					executionuc.SteeringQueued,
					executionuc.SteeringDelivered,
					executionuc.SteeringUncertain,
					executionuc.SteeringRefused,
					executionuc.TargetClosed,
					executionuc.BlockClosed,
					executionuc.TurnConflict,
					executionuc.OverlappingStart,
					executionuc.SubmissionRejected,
					executionuc.Output,
					executionuc.ProcessExit,
					executionuc.ObservationLost:
				}
			}
		}()

		// Act: submit the first prompt, triggering startup retry recovery.
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "hello",
			Context:   "",
		}, false))

		// Assert BackendBound is emitted exactly once with the recovered session ID ("sess-2").
		select {
		case <-settled:
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for turn completion")
		}
		<-doneReader
		close(boundCh)
		boundIDs := make([]string, 0, 1)
		for id := range boundCh {
			boundIDs = append(boundIDs, id)
		}
		require.Equal(t, []string{"sess-2"}, boundIDs)
	})

	t.Run("missing model option without catalog error retries and fails with empty catalog error", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that omits model without logging a catalog TLS timeout.
		countFile := filepath.Join(t.TempDir(), "new-count")
		h, events := launchWithPeer(t, "missing-model", startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, countFile, nil)
		defer func() { _ = h.Close() }()

		// Act: submit retries up to MaxAttempts and fails without binding a backend session.
		err := h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "hello",
			Context:   "",
		}, false)

		// Assert errEmptyModelCatalog is returned after all attempts and no BackendBound event was emitted.
		require.ErrorIs(t, err, errEmptyModelCatalog)
		gotCount, readErr := os.ReadFile(countFile)
		require.NoError(t, readErr)
		require.Equal(t, "3", string(gotCount))
		require.Empty(t, events)
	})

	t.Run("max attempts 1 runs once without sleeping and rejects empty catalog", func(t *testing.T) {
		t.Parallel()

		// Arrange MaxAttempts == 1 with a large initial delay that must never be slept.
		h, events := launchWithPeer(t, "always-timeout", startupRetrySettings{
			MaxAttempts:         1,
			InitialDelaySeconds: 10,
			Multiplier:          1,
			TimeoutSeconds:      30,
		}, "", nil)
		defer func() { _ = h.Close() }()
		start := time.Now()

		// Act: submit runs once and fails immediately without sleeping.
		err := h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "hello",
			Context:   "",
		}, false)

		// Assert immediate failure with the logged catalog TLS diagnostic and no BackendBound.
		require.Error(t, err)
		require.Contains(t, err.Error(), modelCatalogTimeoutErr)
		require.Less(t, time.Since(start), 5*time.Second)
		require.Empty(t, events)
	})

	t.Run("advances logOffset across attempts so stale attempt-1 timeout is ignored on attempt 2", func(t *testing.T) {
		t.Parallel()

		// Arrange a peer that logs a catalog timeout only on attempt 1, then omits model without logging on attempt 2.
		countFile := filepath.Join(t.TempDir(), "new-count")
		h, _ := launchWithPeer(t, "timeout-once", startupRetrySettings{
			MaxAttempts:         2,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, countFile, nil)
		defer func() { _ = h.Close() }()

		// Act: submit retries once after attempt 1's timeout, then fails on attempt 2 without the stale TLS error.
		err := h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "hello",
			Context:   "",
		}, false)

		// Assert attempt 2 returned errEmptyModelCatalog rather than attempt 1's stale TLS timeout.
		require.ErrorIs(t, err, errEmptyModelCatalog)
		gotCount, readErr := os.ReadFile(countFile)
		require.NoError(t, readErr)
		require.Equal(t, "2", string(gotCount))
	})

	t.Run("stale authorization during startup backoff prevents the next session/new", func(t *testing.T) {
		t.Parallel()

		// Arrange a transient first open, then retire the launch once the peer has received it.
		countFile := filepath.Join(t.TempDir(), "new-count")
		h, _ := launchWithPeer(t, "always-timeout", startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, countFile, func() error {
			if _, err := os.Stat(countFile); err == nil {
				return executionuc.ErrStaleHandle
			}
			return nil
		})
		defer func() { _ = h.Close() }()

		// Act: let the real startup timer expire.
		err := h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "hello",
			Context:   "",
		}, false)

		// Assert the peer received only the original session/new, with no replay on denial.
		count, readErr := os.ReadFile(countFile)
		require.NoError(t, readErr)
		require.Equal(t, "1", string(count))
		require.ErrorIs(t, err, executionuc.ErrStaleHandle)
	})

	t.Run("managed discovery at retry authorization blocks reuse before inventory returns", func(t *testing.T) {
		t.Parallel()

		// Arrange a transient first open and close the binding signal at the next preparation barrier.
		countFile := filepath.Join(t.TempDir(), "new-count")
		svc, prepared := preparePeer(t, "always-timeout", startupRetrySettings{
			MaxAttempts:         2,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, countFile)
		ready := make(chan struct{})
		events, _ := setupEvents(t, 71, func() error {
			if _, err := os.Stat(countFile); err == nil {
				close(ready)
			}
			return nil
		})

		// Act with inventory delivery held so it cannot signal discovery on the driver's behalf.
		h, err := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
			Request: executionuc.LaunchRequest{
				AttemptID:   71,
				ID:          "managed",
				PhysicalCWD: dir,
				Agent:       "",
				Depth:       0,
				Epoch:       1,
				BackendID:   "",
				Observation: "",
			},
			DaemonURL: "http://127.0.0.1:1234",
			Proof:     "fixture",
			RetryProof: func() (string, bool) {
				select {
				case <-ready:
					return "", false
				default:
					return "replacement", true
				}
			},
			ListedTools: func(ctx context.Context) ([]string, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
			Guidance: "initial",
		}, events)

		// Assert discovery ran at retry authorization and prevented a second session/new.
		select {
		case _, ok := <-ready:
			require.False(t, ok)
		default:
			require.FailNow(t, "retry authorization did not reach discovery")
		}
		require.Error(t, err)
		require.Nil(t, h)
		count, readErr := os.ReadFile(countFile)
		require.NoError(t, readErr)
		require.Equal(t, "1", string(count))
	})

	for _, tc := range []struct {
		name      string
		mode      string
		id        string
		backendID string
	}{
		{
			name:      "managed default-model launch retries empty catalog until models appear",
			mode:      "default-recover",
			id:        "managed-default",
			backendID: "",
		},
		{
			name:      "managed resume retries empty catalog and rotates bridge proof",
			mode:      "resume-recover",
			id:        "managed-resume",
			backendID: "sess-saved",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a managed peer with empty Model whose first open/resume omits models.
			countFile := filepath.Join(t.TempDir(), "count")
			svc, prepared := preparePeerModel(t, tc.mode, "", startupRetrySettings{
				MaxAttempts:         3,
				InitialDelaySeconds: 0.01,
				Multiplier:          1,
				TimeoutSeconds:      5,
			}, countFile)
			events := make(chan executionuc.DriverEvent)
			ctx := t.Context()
			go func() {
				for {
					select {
					case <-ctx.Done():
						return
					case ev := <-events:
						if ev.Ack != nil {
							ev.Ack <- nil
						}
					}
				}
			}()
			retried := 0

			// Act: open or resume a managed session with no explicit configured model.
			h, err := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
				Request: executionuc.LaunchRequest{
					AttemptID:   71,
					ID:          tc.id,
					PhysicalCWD: dir,
					Agent:       "",
					Depth:       0,
					Epoch:       1,
					BackendID:   tc.backendID,
					Observation: "",
				},
				DaemonURL: "http://127.0.0.1:1234",
				Proof:     "fixture",
				RetryProof: func() (string, bool) {
					retried++
					return "replacement", true
				},
				ListedTools: func(context.Context) ([]string, error) {
					return []string{"init"}, nil
				},
				Guidance: "initial",
			}, events)

			// Assert the open/resume retried, rotated bridge proof, and succeeded.
			require.NoError(t, err)
			require.NotNil(t, h)
			defer func() { _ = h.Close() }()
			require.Equal(t, 1, retried)
			count, readErr := os.ReadFile(countFile)
			require.NoError(t, readErr)
			require.Equal(t, "2", string(count))
		})
	}

	t.Run("context timeout cancels backoff wait promptly", func(t *testing.T) {
		t.Parallel()

		// Arrange a launchSession with a real log file and a long retry delay bounded by a short context deadline.
		logsDir := filepath.Join(t.TempDir(), "acp-logs")
		rawSess, err := Registration(logsDir).Profile.PrepareSession(acp.LaunchContext{
			Snapshot:  acp.LaunchSnapshot{},
			SessionID: "timeout-test",
			CWD:       dir,
		})
		require.NoError(t, err)
		defer func() { _ = rawSess.Close() }()
		agySess, ok := rawSess.(*launchSession)
		require.True(t, ok)

		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()
		calls := 0
		start := time.Now()

		// Act: run openSessionBeforePrompt where attempt 1 logs a catalog timeout and sleeps for 5s.
		_, err = agySess.openSessionBeforePrompt(ctx, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 5,
			Multiplier:          1,
			TimeoutSeconds:      10,
		}, func(context.Context) (handshake.SessionResult, error) {
			calls++
			f, openErr := os.OpenFile(agySess.logPath, os.O_APPEND|os.O_WRONLY, 0o600)
			require.NoError(t, openErr)
			_, writeErr := f.WriteString("ERROR :loadCodeAssist: TLS handshake timeout\n")
			require.NoError(t, writeErr)
			require.NoError(t, f.Close())
			return handshake.SessionResult{
				SessionID:        "s1",
				ConfigOptions:    nil,
				HasConfigOptions: true,
			}, nil
		})

		// Assert wait was canceled promptly by context deadline after attempt 1.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Less(t, time.Since(start), 2*time.Second)
	})
}

// TestLaunchSessionRawTextResetsOnSteeringBoundary verifies Turn 1 notices do not poison a steered turn.
func TestLaunchSessionRawTextResetsOnSteeringBoundary(t *testing.T) {
	t.Parallel()

	// Arrange an Antigravity launchSession wired through updates.Coalescer and submission.State.
	logsDir := filepath.Join(t.TempDir(), "acp-logs")
	sess, err := Registration(logsDir).Profile.PrepareSession(acp.LaunchContext{
		Snapshot:  acp.LaunchSnapshot{},
		SessionID: "steer-reset",
		CWD:       t.TempDir(),
	})
	require.NoError(t, err)
	defer func() { _ = sess.Close() }()

	coalescer := updates.NewCoalescer(nil, nil, sess.NewBlockFilter)
	var nextID int64
	var out bytes.Buffer
	var settled []execution.Settlement
	st := submission.State{
		Epoch:            1,
		Managed:          false,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  false,
		Coalescer:        coalescer,
		Classify:         sess.ClassifyTurn,
		PlanRetry:        nil,
		BeforeTurn:       sess.BeforeTurn,
		CloseOpenBlock:   nil,
		NextID: func() int64 {
			nextID++
			return nextID
		},
		Write: &out,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.TurnSettled {
				if res, ok := ev.Result.Get(); ok {
					settled = append(settled, res)
				}
			}
			return nil
		},
	}

	// Act: stream a Turn 1 failure notice, queue steer, send usage_update and Turn 1 end_turn, then settle Turn 2.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		AttemptID: 71,
		Images:    nil,
		Text:      "turn 1",
		Context:   "",
	}, false))
	coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
			`"content":{"type":"text","text":"⚠ agent executor error: stale turn 1 notice"}}}`,
	), st.Active())
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		AttemptID: 82,
		Images:    nil,
		Text:      "steered turn 2",
		Context:   "",
	}, false))
	evBoundary := coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"usage_update"}}`,
	), st.Active())
	require.True(t, evBoundary.StepBoundary)
	_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, st.Active())

	coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
			`"content":{"type":"text","text":"clean steered answer"}}}`,
	), st.Active())
	_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)

	// Assert Turn 2 settled cleanly with its own answer and without Turn 1's suppressed failure notice.
	require.Len(t, settled, 1)
	require.NoError(t, settled[0].Failure)
	require.Equal(t, "clean steered answer", settled[0].Response)
}

// TestLaunchSessionDelegatedSteerPreservesPoisonEvidence verifies real Antigravity classification preserves
// session-wide poison markers and validation URLs across delegated steering handoffs and reverse RPC errors.
func TestLaunchSessionDelegatedSteerPreservesPoisonEvidence(t *testing.T) {
	t.Parallel()

	newSessionState := func(t *testing.T, id string) (
		*launchSession, *updates.Coalescer, submission.State, *[]execution.Settlement,
	) {
		t.Helper()
		logsDir := filepath.Join(t.TempDir(), "acp-logs")
		rawSess, err := Registration(logsDir).Profile.PrepareSession(acp.LaunchContext{
			Snapshot:  acp.LaunchSnapshot{},
			SessionID: id,
			CWD:       t.TempDir(),
		})
		require.NoError(t, err)
		t.Cleanup(func() { _ = rawSess.Close() })
		ls, ok := rawSess.(*launchSession)
		require.True(t, ok)

		coalescer := updates.NewCoalescer(nil, nil, ls.NewBlockFilter)
		var nextID int64
		var out bytes.Buffer
		var settled []execution.Settlement
		st := submission.State{
			Epoch:            1,
			Managed:          false,
			SupportsSteering: true,
			Instructions:     "",
			NativePrompt:     true,
			FirstPromptSent:  false,
			Coalescer:        coalescer,
			Classify:         ls.ClassifyTurn,
			PlanRetry:        nil,
			BeforeTurn:       ls.BeforeTurn,
			CloseOpenBlock:   nil,
			NextID: func() int64 {
				nextID++
				return nextID
			},
			Write: &out,
			Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
				if ev.Kind == executionuc.TurnSettled {
					if res, ok := ev.Result.Get(); ok {
						settled = append(settled, res)
					}
				}
				return nil
			},
		}
		return ls, coalescer, st, &settled
	}

	t.Run("turn 1 poisoned notice is not erased on early end_turn handoff", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 emitting a suppressed INVALID_THINKING_SIGNATURE notice before steer arrives.
		_, coalescer, st, settled := newSessionState(t, "poison-notice")
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "turn 1",
			Context:   "",
		}, false))
		coalescer.Handle(jsontext.Value(
			`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
				`"content":{"type":"text","text":"⚠ agent executor error: INVALID_THINKING_SIGNATURE"}}}`,
		), st.Active())
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steer",
			Context:   "",
		}, false))

		// Act: Turn 1 returns end_turn.
		_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
			Error:   nil,
		})
		require.NoError(t, err)

		// Assert session settled immediately as NonResumable instead of promoting Turn 2.
		require.False(t, st.Active())
		require.Len(t, *settled, 1)
		require.True(t, (*settled)[0].NonResumable)
		require.ErrorContains(t, (*settled)[0].Failure, "INVALID_THINKING_SIGNATURE")
	})

	t.Run("log poison written between steer dispatch and Turn 1 end_turn fails silent Turn 2", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 + queued Turn 2, then append a poison marker to the private log before Turn 1 end_turn.
		ls, _, st, settled := newSessionState(t, "poison-log")
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "turn 1",
			Context:   "",
		}, false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steer",
			Context:   "",
		}, false))
		require.NoError(
			t,
			os.WriteFile(ls.logPath, []byte("Failed to rebuild agent: INVALID_THINKING_SIGNATURE\n"), 0o600),
		)

		// Act: Turn 1 ends and, if promoted, Turn 2 completes with empty output.
		_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
			Error:   nil,
		})
		require.NoError(t, err)
		if st.Active() {
			_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
				Version: framing.RPCVersion,
				ID:      jsontext.Value("2"),
				Method:  "",
				Params:  nil,
				Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
				Error:   nil,
			})
			require.NoError(t, err)
		}

		// Assert session settled as NonResumable rather than returning an empty success.
		require.False(t, st.Active())
		require.Len(t, *settled, 1)
		require.True(t, (*settled)[0].NonResumable)
	})

	t.Run("reverse steer RPC poison error marks subsequent Turn 1 completion NonResumable", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 + queued Turn 2 where Turn 2 fails with a poisoned RPC error before Turn 1 finishes.
		_, coalescer, st, settled := newSessionState(t, "poison-reverse-rpc")
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "turn 1",
			Context:   "",
		}, false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steer",
			Context:   "",
		}, false))

		// Act: Turn 2 returns INVALID_THINKING_SIGNATURE RPC error, then Turn 1 emits text and returns end_turn.
		_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("2"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"INVALID_THINKING_SIGNATURE"}`),
		})
		require.NoError(t, err)
		coalescer.Handle(jsontext.Value(
			`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
				`"content":{"type":"text","text":"turn1 text"}}}`,
		), st.Active())
		_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
			Error:   nil,
		})
		require.NoError(t, err)

		// Assert session settled as NonResumable so the poisoned conversation cannot be reused.
		require.Len(t, *settled, 1)
		require.True(t, (*settled)[0].NonResumable)
	})

	t.Run(
		"validation URL written between steer dispatch and Turn 1 end_turn stays visible to Turn 2",
		func(t *testing.T) {
			t.Parallel()

			// Arrange Turn 1 + queued Turn 2, then log a validation_url before Turn 1 returns end_turn.
			ls, coalescer, st, settled := newSessionState(t, "validation-url-window")
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
				Trailing:  nil,
				AttemptID: 71,
				Images:    nil,
				Text:      "turn 1",
				Context:   "",
			}, false))
			coalescer.Handle(jsontext.Value(
				`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
					`"content":{"type":"text","text":"turn1 progress"}}}`,
			), st.Active())
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
				Trailing:  nil,
				AttemptID: 82,
				Images:    nil,
				Text:      "steer",
				Context:   "",
			}, false))
			require.NoError(t, os.WriteFile(
				ls.logPath,
				[]byte(
					`{"error":"VALIDATION_REQUIRED","validation_url":"https://accounts.google.com/verify?c=1"}`+"\n",
				),
				0o600,
			))

			// Act: Turn 1 returns end_turn promoting Turn 2, then Turn 2 emits Verification Required.
			_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
				Version: framing.RPCVersion,
				ID:      jsontext.Value("1"),
				Method:  "",
				Params:  nil,
				Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
				Error:   nil,
			})
			require.NoError(t, err)
			require.True(t, st.Active())
			coalescer.Handle(jsontext.Value(
				`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
					`"content":{"type":"text","text":"⚠ Verification Required"}}}`,
			), st.Active())
			_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
				Version: framing.RPCVersion,
				ID:      jsontext.Value("2"),
				Method:  "",
				Params:  nil,
				Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
				Error:   nil,
			})
			require.NoError(t, err)

			// Assert Turn 2 preserved the validation URL from the diagnostic log.
			require.Len(t, *settled, 1)
			require.ErrorContains(t, (*settled)[0].Failure, "https://accounts.google.com/verify?c=1")
		},
	)

	t.Run("stop cancel with poisoned Turn 2 RPC marks domain state non-resumable", func(t *testing.T) {
		t.Parallel()

		// Arrange two in-flight RPCs entering cancel drain where Turn 2 fails with a poisoned RPC error.
		_, _, st, settled := newSessionState(t, "poison-cancel-domain")
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "turn 1",
			Context:   "",
		}, false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steer",
			Context:   "",
		}, false))
		st.BeginCancel()

		// Act: Turn 1 returns canceled, then Turn 2 returns INVALID_THINKING_SIGNATURE.
		_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"` + submission.StopReasonCancelled + `"}`),
			Error:   nil,
		})
		require.NoError(t, err)
		_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("2"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"INVALID_THINKING_SIGNATURE"}`),
		})
		require.NoError(t, err)

		// Assert domain State.Settle transitions the session to Error and denies CanResume.
		require.Len(t, *settled, 1)
		require.False(t, (*settled)[0].Stopped)
		require.True(t, (*settled)[0].NonResumable)
		domainState := (execution.State{}).BeginTurn().Settle((*settled)[0])
		require.Equal(t, execution.Error, domainState.Status)
		require.False(t, domainState.CanResume(true, "agy-sess-1"))
	})

	t.Run("stop cancel isolates ordinary Turn 1 notice from completed Turn 2 answer", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 emitting an ordinary non-fatal notice before entering cancel drain.
		_, coalescer, st, settled := newSessionState(t, "cancel-stale-notice")
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "turn 1",
			Context:   "",
		}, false))
		coalescer.Handle(jsontext.Value(
			`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
				`"content":{"type":"text","text":"⚠ agent executor error: stale turn 1 notice"}}}`,
		), st.Active())
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steer",
			Context:   "",
		}, false))
		st.BeginCancel()

		// Act: Turn 1 returns canceled, then Turn 2 emits clean text and returns end_turn.
		_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"` + submission.StopReasonCancelled + `"}`),
			Error:   nil,
		})
		require.NoError(t, err)
		coalescer.Handle(jsontext.Value(
			`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
				`"content":{"type":"text","text":"clean-turn2"}}}`,
		), st.Active())
		_, _, err = st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("2"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
			Error:   nil,
		})
		require.NoError(t, err)

		// Assert Turn 2 settled cleanly with its own answer without failing on Turn 1's stale notice.
		require.Len(t, *settled, 1)
		require.NoError(t, (*settled)[0].Failure)
		require.Equal(t, "clean-turn2", (*settled)[0].Response)
	})

	t.Run("non-stop Turn 1 canceled with poison notice fails NonResumable instead of promoting", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 emitting INVALID_THINKING_SIGNATURE before non-Stop cancel preemption.
		_, coalescer, st, settled := newSessionState(t, "poison-nonstop-cancel")
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "turn 1",
			Context:   "",
		}, false))
		coalescer.Handle(jsontext.Value(
			`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk",`+
				`"content":{"type":"text","text":"⚠ agent executor error: INVALID_THINKING_SIGNATURE"}}}`,
		), st.Active())
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			AttemptID: 82,
			Images:    nil,
			Text:      "steer",
			Context:   "",
		}, false))

		// Act: Turn 1 returns canceled without Stop.
		_, _, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"` + submission.StopReasonCancelled + `"}`),
			Error:   nil,
		})
		require.NoError(t, err)

		// Assert session settled immediately as NonResumable rather than promoting Turn 2.
		require.False(t, st.Active())
		require.Len(t, *settled, 1)
		require.True(t, (*settled)[0].NonResumable)
	})
}

// TestOptionFallbackThinkingIDOnOpenAndResume verifies thinking_level fallback applies when category is omitted.
func TestOptionFallbackThinkingIDOnOpenAndResume(t *testing.T) {
	t.Parallel()

	// Arrange a fake Antigravity ACP peer that advertises thinking_level without a category field.
	dir := t.TempDir()
	setOptsCapture := filepath.Join(dir, "set-options.log")
	bin := filepath.Join(dir, "fake-agy-fallback-think")
	const script = `#!/bin/sh
think_opt='[{"id":"model","category":"model","currentValue":"m1"},{"id":"thinking_level","category":""}]'
init_caps='{"sessionCapabilities":{"resume":{}}}'
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":%s}}\n' "$id" "$init_caps"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s-fallback","configOptions":%s}}\n' "$id" "$think_opt"
      ;;
    *'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s-fallback","configOptions":%s}}\n' "$id" "$think_opt"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '%s\n' "$line" >> "$SET_OPTS_CAPTURE"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":%s}}\n' "$id" "$think_opt"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	backendRaw, err := json.Marshal(backendSettings{
		AgentsDir:         filepath.Join(dir, "agents"),
		StartupRetry:      defaultStartupRetry(),
		VerificationRetry: defaultVerificationRetry(),
	})
	require.NoError(t, err)
	snapBytes, err := json.Marshal(acp.LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             map[string]string{"SET_OPTS_CAPTURE": setOptsCapture},
		Model:           "",
		Thinking:        "high",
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
	prepared := executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        HandlerID,
		InstalledVersion: verifiedCLIVersion,
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}

	// Act 1: openNewSession via first Submit.
	events := make(chan executionuc.DriverEvent, 16)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		for ev := range events {
			if ev.Ack != nil {
				ev.Ack <- nil
			}
			if ev.Kind == executionuc.TurnSettled {
				return
			}
		}
	}()
	h1, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		AttemptID:   71,
		ID:          "sess-open-think",
		PhysicalCWD: dir,
		Agent:       "worker",
		Depth:       1,
		Epoch:       1,
		BackendID:   "",
		Observation: "",
	}, events)
	require.NoError(t, err)
	require.NoError(t, h1.Submit(t.Context(), executionuc.Input{
		Trailing:  nil,
		AttemptID: 71,
		Images:    nil,
		Text:      "hi",
		Context:   "",
	}, false))
	select {
	case <-doneCh:
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for openNewSession turn")
	}
	require.NoError(t, h1.Close())

	// Act 2: confirmResume on a fresh handle.
	resumeReq := executionuc.LaunchRequest{
		AttemptID:   82,
		ID:          "sess-resume-think",
		PhysicalCWD: dir,
		Agent:       "worker",
		Depth:       1,
		Epoch:       2,
		BackendID:   "s-fallback",
		Observation: "",
	}
	resumeEvents, _ := setupEvents(t, 82, nil)
	h2, err := svc.Launch(t.Context(), prepared, resumeReq, resumeEvents)
	require.NoError(t, err)
	require.NoError(t, h2.ConfirmResume(t.Context(), resumeReq))
	require.NoError(t, h2.Close())

	// Assert both openNewSession and confirmResume applied configId "thinking_level" with value "high".
	captured, err := os.ReadFile(setOptsCapture)
	require.NoError(t, err)
	lines := bytes.Split(bytes.TrimSpace(captured), []byte("\n"))
	require.Len(t, lines, 2)
	for _, line := range lines {
		require.Contains(t, string(line), `"configId":"thinking_level"`)
		require.Contains(t, string(line), `"value":"high"`)
	}
}

// TestManagedHandleInterruptDrainsSettlement verifies that Stop drains the original and the correction independently.
func TestManagedHandleInterruptDrainsSettlement(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{submission.StopReasonCancelled, submission.StopReasonEndTurn} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			checkManagedHandleInterrupt(t, reason)
		})
	}
}

// checkManagedHandleInterrupt exercises usage, genuine block boundaries, and ordered settlement in the Stop drain.
func checkManagedHandleInterrupt(t *testing.T, reason string) {
	t.Helper()

	// Arrange a fake managed Antigravity ACP peer that waits for session/cancel with two outstanding prompts.
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-agy-cancel")
	const script = `#!/bin/sh
original=""
correction=""
update() {
  printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-cancel","update":%s}}\n' "$1"
}
text() {
  update '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"'"$1"'"}}'
}
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":'"$id"',"result":{"sessionId":"s-cancel",' \
        '"configOptions":[{"id":"model","category":"model","currentValue":"m1"}]}}'
      ;;
    *'"method":"session/prompt"'*)
      if [ -z "$original" ]; then
        original="$id"
        text 'work'
      else
        correction="$id"
        update '{"sessionUpdate":"usage_update","used":39,"size":1000}'
        text 'ing'
        update '{"sessionUpdate":"tool_call","toolCallId":"tool","title":"Read","status":"in_progress"}'
        text 'tail'
        update '{"sessionUpdate":"tool_call_update","toolCallId":"tool","status":"completed"}'
        text ' continues'
      fi
      ;;
    *'"method":"session/cancel"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"%s"}}\n' "$original" "$ORIGINAL_STOP_REASON"
      text ' after closure'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"` +
		submission.StopReasonCancelled + `"}}\n' "$correction"
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	backendRaw, err := json.Marshal(backendSettings{
		AgentsDir:         filepath.Join(dir, "agents"),
		StartupRetry:      defaultStartupRetry(),
		VerificationRetry: defaultVerificationRetry(),
	})
	require.NoError(t, err)
	snapBytes, err := json.Marshal(acp.LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             map[string]string{"ORIGINAL_STOP_REASON": reason},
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
	prepared := executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        HandlerID,
		InstalledVersion: verifiedCLIVersion,
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}
	events := make(chan executionuc.DriverEvent)
	observed := make(chan executionuc.DriverEvent, 32)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-events:
				observed <- ev
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}
	}()

	h, err := svc.OpenManaged(ctx, prepared, executionuc.ManagedOpen{
		Request: executionuc.LaunchRequest{
			AttemptID:   1,
			ID:          "managed-cancel",
			PhysicalCWD: dir,
			Agent:       "",
			Depth:       0,
			Epoch:       1,
			BackendID:   "",
			Observation: "",
		},
		DaemonURL: "http://127.0.0.1:1234",
		Proof:     "fixture",
		RetryProof: func() (string, bool) {
			return "replacement", true
		},
		ListedTools: func(context.Context) ([]string, error) {
			return []string{"init"}, nil
		},
		Guidance: "initial",
	}, events)
	require.NoError(t, err)
	defer func() { _ = h.Close() }()

	// Act by waiting for the original answer to start, then steering against that live attempt.
	require.NoError(t, h.Submit(ctx, executionuc.Input{
		Trailing:  nil,
		AttemptID: 1,
		Images:    nil,
		Text:      "first",
		Context:   "",
	}, false))
	var revision int64
	var first executionuc.DriverEvent
	for first.Kind != executionuc.Output {
		first = nextManagedObservation(t, ctx, observed)
		if first.Kind == executionuc.CapabilitiesChanged {
			revision = first.Capabilities.Revision
		}
	}
	steerer, ok := h.(executionuc.ManagedSteerer)
	require.True(t, ok)
	const operation = "correction"
	require.NoError(t, steerer.Steer(ctx, chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 operation,
		Kind:               chat.Steer,
		Text:               "adjust",
		AttemptID:          1,
		CapabilityRevision: revision,
	}, nil))

	// Assert usage leaves the answer and correction open; only the genuine tool call closes the text block.
	require.Equal(t, "work", first.Progress.MustGet().Text)
	require.Equal(t, executionuc.TurnEffect, nextManagedObservation(t, ctx, observed).Kind)
	require.Equal(t, executionuc.ContextUsageUpdated, nextManagedObservation(t, ctx, observed).Kind)
	continued := nextManagedObservation(t, ctx, observed)
	require.Equal(t, executionuc.Output, continued.Kind)
	require.Equal(t, first.ItemID, continued.ItemID)
	require.Equal(t, "ing", continued.Progress.MustGet().Text)
	closed := nextManagedObservation(t, ctx, observed)
	require.Equal(t, executionuc.BlockClosed, closed.Kind)
	require.Equal(t, first.ItemID, closed.ItemID)
	require.True(t, closed.Progress.IsNone())
	require.Equal(t, execution.ToolCall, nextManagedObservation(t, ctx, observed).Progress.MustGet().Kind)
	tail := nextManagedObservation(t, ctx, observed)
	require.Equal(t, "tail", tail.Progress.MustGet().Text)
	require.NotEqual(t, first.ItemID, tail.ItemID)
	require.Equal(t, execution.ToolResult, nextManagedObservation(t, ctx, observed).Progress.MustGet().Kind)
	continued = nextManagedObservation(t, ctx, observed)
	require.Equal(t, tail.ItemID, continued.ItemID)
	require.Equal(t, " continues", continued.Progress.MustGet().Text)

	// Act by canceling both requests. The peer continues streaming after closing the original.
	drained, err := h.Interrupt(ctx)
	require.NoError(t, err)

	// Assert the drain preserves attempt ownership and native order through final settlement.
	require.GreaterOrEqual(t, len(drained), 4)
	for _, ev := range drained {
		require.EqualValues(t, 1, ev.AttemptID)
	}
	require.Equal(t, executionuc.TargetClosed, drained[0].Kind)
	require.Equal(t, executionuc.Output, drained[1].Kind)
	require.Equal(t, tail.ItemID, drained[1].ItemID)
	require.Equal(t, " after closure", drained[1].Progress.MustGet().Text)
	require.Equal(t, executionuc.SteeringUncertain, drained[2].Kind)
	require.Equal(t, operation, drained[2].ItemID)
	settlement := drained[len(drained)-1]
	require.Equal(t, executionuc.TurnSettled, settlement.Kind)
	result := settlement.Result.MustGet()
	require.NoError(t, result.Failure)
	if reason == submission.StopReasonCancelled {
		require.Len(t, drained, 4)
		require.True(t, result.Stopped)
	} else {
		require.Len(t, drained, 5)
		require.False(t, result.Stopped)
		final := drained[3]
		require.Equal(t, executionuc.BlockClosed, final.Kind)
		require.Equal(t, tail.ItemID, final.ItemID)
		require.Equal(t, "tail continues after closure", final.Progress.MustGet().Text)
	}
	require.NoError(t, h.Close())
}

// nextManagedObservation waits for the next event without using timing to sequence the peer.
func nextManagedObservation(
	t *testing.T,
	ctx context.Context,
	observed <-chan executionuc.DriverEvent,
) executionuc.DriverEvent {
	t.Helper()
	select {
	case event := <-observed:
		return event
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return executionuc.DriverEvent{}
	}
}

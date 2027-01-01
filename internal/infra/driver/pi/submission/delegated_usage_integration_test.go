//go:build integration

package submission

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestDelegatedPiRefreshSubmitAndResumeUsage verifies stats window caching, barrier safety, and non-fatal stats errors.
func TestDelegatedPiRefreshSubmitAndResumeUsage(t *testing.T) {
	t.Parallel()

	t.Run("refresh caches window even when tokens are null", func(t *testing.T) {
		t.Parallel()
		// Arrange a delegated transport backed by an in-process pipe peer returning null tokens with a positive window.
		transport, events, cmds := newPipeTransport(t, false, func(cmd framing.Command) string {
			return fmt.Sprintf(
				`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
					`"data":{"contextUsage":{"tokens":null,"contextWindow":64000}}}`,
				cmd.ID,
			)
		})

		// Act by refreshing session usage.
		transport.refreshUsage(t.Context())

		// Assert window capacity is cached and explicit clear event is published.
		require.EqualValues(t, 64000, transport.window.Load())
		require.Equal(t, []string{"get_session_stats"}, cmds())
		require.Len(t, events, 1)
		ev := <-events
		require.Equal(t, uc.ContextUsageUpdated, ev.Kind)
		require.True(t, ev.ContextUsage.IsNone())
	})

	t.Run("submit queries stats after barrier and tolerates stats failure", func(t *testing.T) {
		t.Parallel()
		// Arrange a delegated peer that refuses get_session_stats and accepts prompt.
		transport, events, cmds := newPipeTransport(t, false, func(cmd framing.Command) string {
			if cmd.Type == "get_session_stats" {
				return fmt.Sprintf(
					`{"type":"response","command":"get_session_stats","id":%q,"success":false,"error":"stats unsupported"}`,
					cmd.ID,
				)
			}
			return fmt.Sprintf(
				`{"type":"response","command":"prompt","id":%q,"success":true,"data":{"disposition":"started"}}`+"\n"+
					`{"type":"agent_settled","aborted":false}`,
				cmd.ID,
			)
		})
		go autoAckBarriers(t, events, nil)

		// Act by submitting the first prompt while window is still unknown.
		err := SubmitPrompt(t.Context(), transport, uc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 1,
			Text:      "hello",
			Frozen:    "",
			Context:   "",
		}, false)

		// Assert stats was queried after barrier without failing prompt submission.
		require.NoError(t, err)
		require.Equal(t, []string{"get_session_stats", framing.CommandPrompt}, cmds())
	})

	t.Run("submit writes zero bytes when intent barrier fails", func(t *testing.T) {
		t.Parallel()
		// Arrange a delegated transport whose intent barrier fails.
		transport, events, cmds := newPipeTransport(t, false, func(cmd framing.Command) string {
			return fmt.Sprintf(`{"type":"response","command":%q,"id":%q,"success":true}`, cmd.Type, cmd.ID)
		})
		go autoAckBarriers(t, events, errors.New("barrier rejected"))

		// Act by attempting to submit a prompt.
		err := SubmitPrompt(t.Context(), transport, uc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 1,
			Text:      "blocked",
			Frozen:    "",
			Context:   "",
		}, false)

		// Assert submission fails with the barrier error and sends no commands to the peer.
		require.ErrorContains(t, err, "barrier rejected")
		require.Empty(t, cmds())
	})

	t.Run(
		"refresh suppresses all-zero fresh session stats and replaces drifted totals authoritatively",
		func(t *testing.T) {
			t.Parallel()
			// Arrange a peer returning all-zero stats first, then authoritative non-zero stats on follow-up refresh.
			callCount := 0
			transport, events, _ := newPipeTransport(t, false, func(cmd framing.Command) string {
				callCount++
				if callCount == 1 {
					return fmt.Sprintf(
						`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
							`"data":{"assistantMessages":0,"tokens":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0},`+
							`"cost":0,"contextUsage":{"tokens":0,"contextWindow":64000}}}`,
						cmd.ID,
					)
				}
				return fmt.Sprintf(
					`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
						`"data":{"assistantMessages":2,"tokens":{"input":300,"output":80,"cacheRead":120,"cacheWrite":20,"total":520},`+
						`"cost":0.145,"contextUsage":{"tokens":24000,"contextWindow":64000}}}`,
					cmd.ID,
				)
			})

			// Act on a brand-new empty session; assert only ContextUsageUpdated emits (no all-zero SessionUsageUpdated).
			transport.refreshUsage(t.Context())
			require.Len(t, events, 1)
			first := <-events
			require.Equal(t, uc.ContextUsageUpdated, first.Kind)

			// Act by simulating a live delta, then refreshing from authoritative backend stats.
			_, delta := decodeMessageUsage(
				[]byte(
					`{"role":"assistant","usage":{"input":10,"output":5,`+
						`"cacheRead":0,"cacheWrite":0,"totalTokens":15,"cost":{"total":0.01}}}`,
				),
				0,
			)
			require.True(t, delta.IsSome())
			require.True(t, transport.applyUsageDelta(delta.MustGet()).IsSome())
			transport.refreshUsage(t.Context())

			// Assert refreshUsage authoritatively replaces totals (520 total, 440 input=300+120+20, 120 cached, 0.145 USD).
			require.Len(t, events, 2)
			ctxEv := <-events
			require.Equal(t, uc.ContextUsageUpdated, ctxEv.Kind)
			sumEv := <-events
			require.Equal(t, uc.SessionUsageUpdated, sumEv.Kind)
			require.Equal(t, mo.Some(execution.SessionUsage{
				TotalTokens:       mo.Some(int64(520)),
				InputTokens:       mo.Some(int64(440)),
				OutputTokens:      mo.Some(int64(80)),
				CachedInputTokens: mo.Some(int64(120)),
				Cost: mo.Some(execution.SessionCost{
					Amount:   0.145,
					Currency: "USD",
				}),
			}), sumEv.SessionUsage)
		},
	)

	t.Run(
		"confirm resume caches window, refreshes usage, and avoids duplicate stats on next prompt",
		func(t *testing.T) {
			t.Parallel()
			// Arrange a resumed transport with a valid persisted Pi session header and peer handlers.
			req, sessionFile := savedResumeSession(t)
			transport, events, cmds := newPipeTransport(t, true, func(cmd framing.Command) string {
				switch cmd.Type {
				case framing.CommandGetState:
					return fmt.Sprintf(
						`{"type":"response","command":"get_state","id":%q,"success":true,`+
							`"data":{"sessionId":"native-1","sessionFile":%q,"messageCount":2,"isCompacting":false,`+
							`"model":{"provider":"p","id":"m","contextWindow":128000}}}`,
						cmd.ID,
						sessionFile,
					)
				case "get_session_stats":
					return fmt.Sprintf(
						`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
							`"data":{"assistantMessages":1,"tokens":{"input":100,"output":25,`+
							`"cacheRead":50,"cacheWrite":0,"total":175},"cost":0.02,`+
							`"contextUsage":{"tokens":54000,"contextWindow":128000}}}`,
						cmd.ID,
					)
				default:
					return fmt.Sprintf(
						`{"type":"response","command":"prompt","id":%q,"success":true,"data":{"disposition":"started"}}`,
						cmd.ID,
					)
				}
			})

			// Act by confirming resume before starting the prompt barrier consumer.
			err := ConfirmResume(t.Context(), transport, req)

			// Assert window capacity is cached and both context and cumulative snapshots were published.
			require.NoError(t, err)
			require.EqualValues(t, 128000, transport.window.Load())
			require.Len(t, events, 2)
			ctxEv := <-events
			require.Equal(t, uc.ContextUsageUpdated, ctxEv.Kind)
			require.Equal(t, mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(54000)),
				LimitTokens: 128000,
			}), ctxEv.ContextUsage)
			sumEv := <-events
			require.Equal(t, uc.SessionUsageUpdated, sumEv.Kind)
			require.Equal(t, mo.Some(execution.SessionUsage{
				TotalTokens:       mo.Some(int64(175)),
				InputTokens:       mo.Some(int64(150)),
				OutputTokens:      mo.Some(int64(25)),
				CachedInputTokens: mo.Some(int64(50)),
				Cost: mo.Some(execution.SessionCost{
					Amount:   0.02,
					Currency: "USD",
				}),
			}), sumEv.SessionUsage)

			// Act by immediately submitting the initial resumed prompt (followUp = false).
			go autoAckBarriers(t, events, nil)
			require.NoError(t, SubmitPrompt(t.Context(), transport, uc.Input{
				Trailing:  nil,
				Images:    nil,
				AttemptID: 2,
				Text:      "resume turn",
				Frozen:    "",
				Context:   "",
			}, false))

			// Assert get_session_stats ran once during ConfirmResume and was not duplicated on SubmitPrompt.
			require.Equal(t, []string{
				framing.CommandGetState, "get_session_stats", framing.CommandPrompt,
			}, cmds())
		},
	)

	t.Run(
		"reused handle with followUp true skips stats when known and recovers when baseline failed",
		func(t *testing.T) {
			t.Parallel()
			// Arrange a resumed transport whose initial stats query fails, then recovers on a reused-handle prompt.
			var statsAttempt atomic.Int32
			transport, events, cmds := newPipeTransport(t, true, func(cmd framing.Command) string {
				if cmd.Type == "get_session_stats" {
					if statsAttempt.Add(1) == 1 {
						return fmt.Sprintf(
							`{"type":"response","command":"get_session_stats","id":%q,"success":false,"error":"temporary"}`,
							cmd.ID,
						)
					}
					return fmt.Sprintf(
						`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
							`"data":{"assistantMessages":2,"tokens":{"input":40000,"output":10000,`+
							`"cacheRead":20000,"cacheWrite":10000,"total":80000},"cost":0.8,`+
							`"contextUsage":{"tokens":25000,"contextWindow":128000}}}`,
						cmd.ID,
					)
				}
				return fmt.Sprintf(
					`{"type":"response","command":"prompt","id":%q,"success":true,"data":{"disposition":"started"}}`+"\n"+
						`{"type":"agent_settled","aborted":false}`,
					cmd.ID,
				)
			})
			transport.window.Store(128000)

			// Act with a failed stats query and a priced assistant message before recovery.
			transport.refreshUsage(t.Context())
			stream := NewStream(SettlementCallbacks{
				Reset:       func() {},
				AdvanceTurn: func() {},
				Observe:     func(framing.Envelope, bool) ([]execution.Progress, int64) { return nil, 0 },
				Settle:      nil,
			})
			stream.active = true
			pricedMsg := framing.Envelope{
				ParentToolCallID: "",
				Type:             framing.EventMessageEnd,
				ID:               "",
				Message: []byte(
					`{"role":"assistant","stopReason":"stop","usage":{` +
						`"input":1000,"output":200,"cacheRead":0,"cacheWrite":0,"totalTokens":1200,"cost":{"total":0.02}}}`,
				),
				Aborted:       nil,
				ExtensionPath: "",
				Event:         "",
				Error:         "",
				Steering:      nil,
				FollowUp:      nil,
				Method:        "",
				NotifyType:    "",
				Update: framing.AssistantUpdate{
					Type:  "",
					Delta: "",
				},
				ToolCallID: "",
				ToolName:   "",
				Args:       nil,
				Result:     nil,
				Entry:      nil,
				IsError:    false,
			}
			require.NoError(t, stream.ObserveRecord(t.Context(), transport, pricedMsg))

			// Assert only ContextUsageUpdated emitted (no SessionUsageUpdated overwriting persisted totals).
			require.Len(t, events, 1)
			ctxOnly := <-events
			require.Equal(t, uc.ContextUsageUpdated, ctxOnly.Kind)
			require.Equal(t, mo.Some(int64(1200)), ctxOnly.ContextUsage.MustGet().UsedTokens)

			// Act by submitting on the reused handle (followUp = true) while baseline is still unknown,
			// then submitting a second followUp = true once baseline and window are both established.
			usageEvents := make(chan execution.SessionUsage, 4)
			go func() {
				for {
					select {
					case ev := <-events:
						if ev.Ack != nil {
							ev.Ack <- nil
						}
						if ev.Kind == uc.SessionUsageUpdated {
							usageEvents <- ev.SessionUsage.MustGet()
						}
					case <-t.Context().Done():
						return
					}
				}
			}()
			require.NoError(t, SubmitPrompt(t.Context(), transport, uc.Input{
				Trailing:  nil,
				Images:    nil,
				AttemptID: 3,
				Text:      "recover turn",
				Frozen:    "",
				Context:   "",
			}, true))
			require.NoError(t, SubmitPrompt(t.Context(), transport, uc.Input{
				Trailing:  nil,
				Images:    nil,
				AttemptID: 4,
				Text:      "steady turn",
				Frozen:    "",
				Context:   "",
			}, true))
			require.NoError(t, stream.ObserveRecord(t.Context(), transport, pricedMsg))

			// Assert followUp=true retried stats once to recover, skipped stats on the steady turn,
			// and incremented cleanly once on top of the recovered 80000 baseline.
			require.Equal(
				t,
				[]string{"get_session_stats", "get_session_stats", framing.CommandPrompt, framing.CommandPrompt},
				cmds(),
			)
			firstUsage := <-usageEvents
			secondUsage := <-usageEvents
			require.Equal(t, mo.Some(int64(80000)), firstUsage.TotalTokens)
			require.Equal(t, mo.Some(int64(81200)), secondUsage.TotalTokens)
			require.InDelta(t, 0.82, secondUsage.Cost.MustGet().Amount, 1e-9)
		},
	)
}

// savedResumeSession creates a persisted Pi session matching the delegated launch.
func savedResumeSession(t *testing.T) (uc.LaunchRequest, string) {
	t.Helper()
	dir := t.TempDir()
	sessionFile := filepath.Join(dir, "native-1.jsonl")
	header := fmt.Sprintf(
		`{"type":"session","id":"native-1","cwd":%q,"timestamp":"2026-01-01T00:00:00.000Z"}`+"\n",
		dir,
	)
	require.NoError(t, os.WriteFile(sessionFile, []byte(header), 0o600))
	req := uc.LaunchRequest{
		ID:          "sf-1",
		Agent:       "worker",
		Depth:       1,
		Epoch:       3,
		AttemptID:   2,
		BackendID:   "native-1",
		PhysicalCWD: dir,

		SessionUsage: mo.None[execution.SessionUsage](),
	}

	return req, sessionFile
}

// TestCompactingResume refuses a busy session before requesting usage or sending a prompt.
func TestCompactingResume(t *testing.T) {
	t.Parallel()
	// Arrange an otherwise resumable session undergoing compaction.
	req, file := savedResumeSession(t)
	transport, _, cmds := newPipeTransport(t, true, func(cmd framing.Command) string {
		return fmt.Sprintf(
			`{"type":"response","command":%q,"id":%q,"success":true,`+
				`"data":{"sessionId":"native-1","sessionFile":%q,"messageCount":2,"isCompacting":true}}`,
			cmd.Type, cmd.ID, file,
		)
	})
	// Act on the cold resume.
	err := ConfirmResume(t.Context(), transport, req)
	// Assert the state check alone rejects the launch.
	require.Error(t, err)
	require.Equal(t, []string{framing.CommandGetState}, cmds())
}

// newPipeTransport wires an os.Pipe peer goroutine to Transport and Stream.Consume for RPC tests.
func newPipeTransport(
	t *testing.T,
	resumed bool,
	respond func(framing.Command) string,
) (*Transport, chan uc.DriverEvent, func() []string) {
	t.Helper()
	peerR, daemonW, err := os.Pipe()
	require.NoError(t, err)
	events := make(chan uc.DriverEvent, 16)
	readerDone := make(chan struct{})
	transport := NewTransport(&proc.Process{
		Input:      daemonW,
		Output:     nil,
		LaunchedAt: time.Now(),
	}, readerDone, 3, resumed, events)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe:     func(framing.Envelope, bool) ([]execution.Progress, int64) { return nil, 0 },
		Settle: func(*bool) SettlementResult {
			return SettlementResult{
				Settlement: execution.Settlement{
					Response:     "ok",
					Failure:      nil,
					Stopped:      false,
					NonResumable: false,
				},
				Aborted:    false,
				HasFailure: false,
			}
		},
	})
	var seen []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(readerDone)
		scanner := bufio.NewScanner(peerR)
		for scanner.Scan() {
			var cmd framing.Command
			if unmarshalErr := json.Unmarshal(scanner.Bytes(), &cmd); unmarshalErr != nil {
				return
			}
			seen = append(seen, cmd.Type)
			for line := range strings.SplitSeq(respond(cmd), "\n") {
				if line == "" {
					continue
				}
				var env framing.Envelope
				if unmarshalErr := json.Unmarshal([]byte(line), &env); unmarshalErr != nil {
					return
				}
				if consumeErr := stream.Consume(
					t.Context(),
					transport,
					[]byte(line),
					env,
					func(ctx context.Context, s *Stream, rec framing.Envelope) error {
						return s.ObserveRecord(ctx, transport, rec)
					},
				); consumeErr != nil {
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		_ = daemonW.Close()
		<-done
		_ = peerR.Close()
	})
	return transport, events, func() []string {
		_ = daemonW.Close()
		<-done
		return seen
	}
}

// autoAckBarriers drains barrier events on events until the test context cancels.
func autoAckBarriers(t *testing.T, events <-chan uc.DriverEvent, replyErr error) {
	t.Helper()
	for {
		select {
		case ev := <-events:
			if ev.Ack != nil {
				ev.Ack <- replyErr
			}
		case <-t.Context().Done():
			return
		}
	}
}

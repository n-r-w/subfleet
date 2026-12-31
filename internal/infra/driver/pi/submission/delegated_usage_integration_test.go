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
		transport, events, cmds := newPipeTransport(t, func(cmd framing.Command) string {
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
		transport, events, cmds := newPipeTransport(t, func(cmd framing.Command) string {
			if cmd.Type == "get_session_stats" {
				return fmt.Sprintf(
					`{"type":"response","command":"get_session_stats","id":%q,"success":false,"error":"stats unsupported"}`,
					cmd.ID,
				)
			}
			return fmt.Sprintf(
				`{"type":"response","command":"prompt","id":%q,"success":true,"data":{"disposition":"started"}}`,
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
			Context:   "",
		}, false)

		// Assert stats was queried after barrier without failing prompt submission.
		require.NoError(t, err)
		require.Equal(t, []string{"get_session_stats", framing.CommandPrompt}, cmds())
	})

	t.Run("submit writes zero bytes when intent barrier fails", func(t *testing.T) {
		t.Parallel()
		// Arrange a delegated transport whose intent barrier fails.
		transport, events, cmds := newPipeTransport(t, func(cmd framing.Command) string {
			return fmt.Sprintf(`{"type":"response","command":%q,"id":%q,"success":true}`, cmd.Type, cmd.ID)
		})
		go autoAckBarriers(t, events, errors.New("barrier rejected"))

		// Act by attempting to submit a prompt.
		err := SubmitPrompt(t.Context(), transport, uc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 1,
			Text:      "blocked",
			Context:   "",
		}, false)

		// Assert submission fails with the barrier error and sends no commands to the peer.
		require.ErrorContains(t, err, "barrier rejected")
		require.Empty(t, cmds())
	})

	t.Run("confirm resume stores model window and refreshes usage", func(t *testing.T) {
		t.Parallel()
		// Arrange a valid persisted Pi session header and a peer replying to get_state and get_session_stats.
		dir := t.TempDir()
		sessionFile := filepath.Join(dir, "native-1.jsonl")
		header := fmt.Sprintf(
			`{"type":"session","id":"native-1","cwd":%q,"timestamp":"2026-01-01T00:00:00.000Z"}`+"\n",
			dir,
		)
		require.NoError(t, os.WriteFile(sessionFile, []byte(header), 0o600))
		transport, events, cmds := newPipeTransport(t, func(cmd framing.Command) string {
			if cmd.Type == framing.CommandGetState {
				return fmt.Sprintf(
					`{"type":"response","command":"get_state","id":%q,"success":true,`+
						`"data":{"sessionId":"native-1","sessionFile":%q,"messageCount":2,`+
						`"model":{"provider":"p","id":"m","contextWindow":128000}}}`,
					cmd.ID,
					sessionFile,
				)
			}
			return fmt.Sprintf(
				`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
					`"data":{"contextUsage":{"tokens":54000,"contextWindow":128000}}}`,
				cmd.ID,
			)
		})

		// Act by confirming resume.
		err := ConfirmResume(t.Context(), transport, uc.LaunchRequest{
			ID:          "sf-1",
			Agent:       "worker",
			Depth:       1,
			Epoch:       3,
			AttemptID:   2,
			BackendID:   "native-1",
			PhysicalCWD: dir,
			Observation: "",
		})

		// Assert model window is cached, get_session_stats ran, and usage was published.
		require.NoError(t, err)
		require.EqualValues(t, 128000, transport.window.Load())
		require.Equal(t, []string{framing.CommandGetState, "get_session_stats"}, cmds())
		require.Len(t, events, 1)
		ev := <-events
		require.Equal(t, uc.ContextUsageUpdated, ev.Kind)
		require.Equal(t, mo.Some(execution.ContextUsage{
			UsedTokens:  mo.Some(int64(54000)),
			LimitTokens: 128000,
		}), ev.ContextUsage)
	})

	t.Run(
		"refresh suppresses all-zero fresh session stats and replaces drifted totals authoritatively",
		func(t *testing.T) {
			t.Parallel()
			// Arrange a peer returning all-zero stats first, then authoritative non-zero stats on follow-up refresh.
			callCount := 0
			transport, events, _ := newPipeTransport(t, func(cmd framing.Command) string {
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
			live := transport.addMessageUsage(
				[]byte(
					`{"role":"assistant","usage":{"input":10,"output":5,` +
						`"cacheRead":0,"cacheWrite":0,"totalTokens":15,"cost":{"total":0.01}}}`,
				),
			)
			require.True(t, live.IsSome())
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

	t.Run("submit refreshes stats on follow-up idle turn even when window is already cached", func(t *testing.T) {
		t.Parallel()
		// Arrange a peer replying to get_session_stats and prompt while transport already knows window capacity.
		transport, events, cmds := newPipeTransport(t, func(cmd framing.Command) string {
			if cmd.Type == "get_session_stats" {
				return fmt.Sprintf(
					`{"type":"response","command":"get_session_stats","id":%q,"success":true,`+
						`"data":{"assistantMessages":1,"tokens":{"input":100,"output":25,`+
						`"cacheRead":50,"cacheWrite":0,"total":175},"cost":0.02}}`,
					cmd.ID,
				)
			}
			return fmt.Sprintf(
				`{"type":"response","command":"prompt","id":%q,"success":true,"data":{"disposition":"started"}}`,
				cmd.ID,
			)
		})
		transport.window.Store(64000)
		go autoAckBarriers(t, events, nil)

		// Act by submitting a non-steering idle prompt.
		err := SubmitPrompt(t.Context(), transport, uc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 2,
			Text:      "next turn",
			Context:   "",
		}, false)

		// Assert get_session_stats still ran after the intent barrier and before prompt.
		require.NoError(t, err)
		require.Equal(t, []string{"get_session_stats", framing.CommandPrompt}, cmds())
	})
}

// newPipeTransport wires a real os.Pipe peer goroutine to Transport and Stream.Consume for RPC tests.
func newPipeTransport(
	t *testing.T,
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
	}, readerDone, 3, events)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: func() {},
		Observe:     func(framing.Envelope, bool) ([]execution.Progress, int64) { return nil, 0 },
		Settle:      nil,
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
			reply := respond(cmd)
			var env framing.Envelope
			if unmarshalErr := json.Unmarshal([]byte(reply), &env); unmarshalErr != nil {
				return
			}
			if consumeErr := stream.Consume(
				t.Context(),
				transport,
				[]byte(reply),
				env,
				func(ctx context.Context, s *Stream, rec framing.Envelope) error {
					return s.ObserveRecord(ctx, transport, rec)
				},
			); consumeErr != nil {
				return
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

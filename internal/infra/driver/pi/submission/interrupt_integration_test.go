//go:build integration

package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestInterruptWire checks the private companion's independent correlation across reply order and loss.
func TestInterruptWire(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{
		"abort first", "wake first", "missing abort", "missing wake", "command fault", "reader fault",
		"reader exit", "natural settlement", "unqualified", "delegated",
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange a real RPC pipe and an ordered reader driven by the test peer.
			process, err := proc.StartProcess(t.Context(), "test", "RPC", "cat", "", nil, nil, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = process.Close() })
			frames := make(chan framing.Command, 2)
			go func() {
				defer close(frames)
				for line, readErr := range common.StdoutLines(process.Output) {
					if readErr != nil {
						return
					}
					var command framing.Command
					if json.Unmarshal(line, &command) == nil {
						frames <- command
					}
				}
			}()
			const wake = "wake-private"
			readerErr := errors.New("original pipe read cause")
			transport := NewTransport(process, make(chan struct{}), 41, false, nil)
			paired := scenario != "unqualified" && scenario != "delegated"
			if scenario != "delegated" {
				ext := launch.Extension{
					ID:          "",
					Nonce:       "nonce",
					WakeCommand: wake,
				}
				transport.Attach(ext, "", false)
				transport.managed.wakeVerified.Store(paired)
			}
			stream := NewStream(SettlementCallbacks{
				Reset:       nil,
				AdvanceTurn: nil,
				Observe:     nil,
				Settle: func(flag *bool) SettlementResult {
					return SettlementResult{
						Settlement: execution.Settlement{},
						Aborted:    *flag,
						HasFailure: false,
					}
				},
			})
			stream.active = scenario == "natural settlement"
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			type result struct {
				events []uc.DriverEvent
				err    error
			}
			done := make(chan result, 1)

			// Act by interrupting once and consuming only replies for records actually written.
			go func() {
				events, err := InterruptTurn(ctx, transport)
				done <- result{
					events: events,
					err:    err,
				}
			}()
			next := func() framing.Command {
				t.Helper()
				select {
				case command := <-frames:
					return command
				case <-ctx.Done():
					t.Fatal("missing Pi RPC command")
					return framing.Command{}
				}
			}
			consume := func(text string) error {
				record, ok := framing.DecodeEnvelope([]byte(text))
				require.True(t, ok)
				return stream.Consume(t.Context(), transport, []byte(text), record,
					func(ctx context.Context, s *Stream, e framing.Envelope) error {
						return s.ObserveRecord(ctx, transport, e)
					})
			}
			abort := next()
			require.Equal(t, "abort", abort.Type)
			abortReply := fmt.Sprintf(`{"type":"response","id":%q,"command":"abort","success":true}`, abort.ID)
			if !paired {
				require.NoError(t, consume(abortReply))
				observed := <-done
				if scenario == "unqualified" {
					require.Error(t, observed.err)
				} else {
					require.NoError(t, observed.err)
				}
				require.Empty(t, observed.events)
				return
			}
			companion := next()
			require.Equal(t, "prompt", companion.Type)
			require.NotEqual(t, abort.ID, companion.ID)
			require.NotNil(t, companion.Message)
			require.Equal(t, "/"+wake, *companion.Message)
			wakeReply := fmt.Sprintf(
				`{"type":"response","id":%q,"command":"prompt","success":true,"data":{"disposition":"handled"}}`,
				companion.ID,
			)
			switch scenario {
			case "wake first":
				require.NoError(t, consume(wakeReply))
				require.NoError(t, consume(wakeReply))
				require.NoError(t, consume(abortReply))
			case "missing abort":
				require.NoError(t, consume(wakeReply))
			case "missing wake":
				require.NoError(t, consume(abortReply))
			case "command fault":
				require.NoError(t, consume(`{"type":"extension_error","event":"command",`+
					`"extensionPath":"command:wake-private","error":"wake failed"}`))
				require.NoError(t, consume(wakeReply))
				require.NoError(t, consume(abortReply))
			case "reader fault":
				require.NoError(t, consume(abortReply))
				require.Error(t, consume(`{"type":"extension_error","event":"agent_before_settle",`+
					`"extensionPath":"bridge","error":"delivery failed"}`))
			case "reader exit":
				require.NoError(t, consume(wakeReply))
				transport.PublishLoss(t.Context(), readerErr)
			case "natural settlement":
				require.NoError(t, consume(wakeReply))
				require.NoError(t, consume(`{"type":"agent_settled","aborted":false}`))
				require.NoError(t, consume(abortReply))
			default:
				require.NoError(t, consume(abortReply))
				require.NoError(t, consume(abortReply))
				require.NoError(t, consume(wakeReply))
			}

			// Assert neither correlation acts as user input; loss and settlement retain their causes.
			observed := <-done
			switch scenario {
			case "missing abort", "missing wake":
				require.ErrorIs(t, observed.err, context.DeadlineExceeded)
			case "command fault":
				require.ErrorContains(t, observed.err, "wake failed")
			case "reader fault":
				require.ErrorContains(t, observed.err, "delivery failed")
				require.Len(t, observed.events, 1)
				require.Equal(t, uc.ObservationLost, observed.events[0].Kind)
			case "reader exit":
				require.ErrorIs(t, observed.err, readerErr)
				require.Len(t, observed.events, 1)
				require.ErrorIs(t, observed.events[0].Cause, readerErr)
			case "natural settlement":
				require.NoError(t, observed.err)
				require.Len(t, observed.events, 2)
				require.Equal(t, uc.TargetClosed, observed.events[0].Kind)
				require.Equal(t, uc.TurnSettled, observed.events[1].Kind)
			default:
				require.NoError(t, observed.err)
				require.Empty(t, observed.events)
			}
		})
	}
}

// TestPairedInterruptPartialWrite retains the one abort already delivered to a peer that closes stdin.
func TestPairedInterruptPartialWrite(t *testing.T) {
	t.Parallel()
	// Arrange a real peer that consumes only the first line and closes the command pipe.
	script := `IFS= read -r abort || exit 1; printf '%s\n' "$abort"; exec 0<&-; printf 'peer closed stdin\n' >&2`
	process, err := proc.StartProcess(t.Context(), "test", "RPC", "/bin/sh", "", []string{"-c", script}, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = process.Close() })
	readerDone := make(chan struct{})
	transport := NewTransport(process, readerDone, 41, false, nil)
	const beyondPipeBuffer = 1 << 20
	// A normally short wake invocation is enlarged here to force an observable OS partial write.
	ext := launch.Extension{
		ID:          "",
		Nonce:       "nonce",
		WakeCommand: strings.Repeat("x", beyondPipeBuffer),
	}
	transport.Attach(ext, "", false)
	transport.managed.wakeVerified.Store(true)
	written := make(chan []framing.Command, 1)
	go func() {
		defer close(readerDone)
		var frames []framing.Command
		var readErr error
		for line, lineErr := range common.StdoutLines(process.Output) {
			if lineErr != nil {
				readErr = lineErr
				break
			}
			var frame framing.Command
			if json.Unmarshal(line, &frame) == nil {
				frames = append(frames, frame)
			}
		}
		written <- frames
		transport.PublishLoss(t.Context(), readErr)
	}()

	// Act by writing the pair into the peer's closing pipe.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = InterruptTurn(ctx, transport)

	// Assert the abort went out once, the pair failed, and original reader diagnostics survived.
	require.ErrorIs(t, err, syscall.EPIPE)
	require.ErrorContains(t, err, "peer closed stdin")
	frames := <-written
	require.Len(t, frames, 1)
	require.Equal(t, "abort", frames[0].Type)
	<-readerDone
}

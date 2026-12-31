//go:build integration

package submission

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestSteerReadiness waits for the same reply without monopolizing RPCs or obtaining an early grant.
func TestSteerReadiness(t *testing.T) {
	t.Parallel()
	// Arrange a responsive peer whose active reply is already compacting.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transport, stream, frames, events := steerWire(t, ctx)
	result := make(chan error, 1)
	go func() { result <- transport.Steer(ctx, wireCorrection(), nil) }()
	first := nextSteerFrame(t, ctx, frames)
	require.Equal(t, framing.CommandGetState, first.Type)
	require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(first.ID, true, 0)))

	// Act by issuing an independent read while the native queue remains unavailable.
	read := make(chan error, 1)
	go func() { read <- transport.query(ctx, framing.CommandGetCommands, nil) }()
	for {
		frame := nextSteerFrame(t, ctx, frames)
		if frame.Type == framing.CommandGetCommands {
			line := fmt.Sprintf(`{"type":"response","id":%q,"success":true}`, frame.ID)
			require.NoError(t, consumeSteerRecord(ctx, stream, transport, line))
			break
		}
		require.Equal(t, framing.CommandGetState, frame.Type)
		require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(frame.ID, false, 1)))
	}
	// Assert the independent call completed and the waiting correction has not requested authorization.
	require.NoError(t, <-read)
	require.Empty(t, events)
	require.Empty(t, result)

	// Act by releasing native readiness.
	state := nextSteerFrame(t, ctx, frames)
	require.Equal(t, framing.CommandGetState, state.Type)
	require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(state.ID, false, 0)))
	grant := nextSteerEvent(t, ctx, events)
	require.Equal(t, uc.TurnEffect, grant.Kind)
	require.Equal(t, int64(9), grant.AttemptID)
	require.Equal(t, "correction", grant.ItemID)
	require.Equal(t, uint64(41), grant.HandleEpoch)
	require.Empty(t, frames)
	grant.Ack <- uc.ErrStaleHandle
	require.ErrorIs(t, <-result, uc.ErrStaleHandle)
	require.Empty(t, frames)
}

// TestSteerRefusal orders negative wire evidence before worker release.
func TestSteerRefusal(t *testing.T) {
	t.Parallel()
	for _, stopping := range []bool{false, true} {
		name := "active worker"
		if stopping {
			name = "canceled worker"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testSteerRefusal(t, stopping)
		})
	}
}

// testSteerRefusal checks the same ordered evidence during working and after Stop cancels submission.
func testSteerRefusal(t *testing.T, stopping bool) {
	t.Helper()
	// Arrange a granted correction with a ready target and a live observation context.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transport, stream, frames, events := steerWire(t, ctx)
	job, cancelJob := context.WithCancel(ctx)
	defer cancelJob()
	result := make(chan error, 1)
	go func() { result <- transport.Steer(job, wireCorrection(), nil) }()
	state := nextSteerFrame(t, ctx, frames)
	require.Equal(t, framing.CommandGetState, state.Type)
	require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(state.ID, false, 0)))
	grant := nextSteerEvent(t, ctx, events)
	require.Equal(t, uc.TurnEffect, grant.Kind)
	grant.Ack <- nil
	steer := nextSteerFrame(t, ctx, frames)
	require.Equal(t, commandSteer, steer.Type)

	// Act on a definitive rejection addressed to that native operation, possibly after Stop.
	if stopping {
		cancelJob()
		require.ErrorIs(t, <-result, context.Canceled)
		// Stop's own RPC must not replace the canceled correction's wire correlation.
		cleared := make(chan error, 1)
		go func() { cleared <- transport.ClearQueue(ctx) }()
		cleanup := nextSteerFrame(t, ctx, frames)
		require.Equal(t, clearQueue, cleanup.Type)
		require.NoError(t, consumeSteerRecord(ctx, stream, transport, fmt.Sprintf(
			`{"type":"response","id":%q,"command":"clear_queue","success":true}`, cleanup.ID,
		)))
		require.NoError(t, <-cleared)
	}
	const refused = "correction rejected by Pi"
	observed := make(chan error, 1)
	go func() {
		observed <- consumeSteerRecord(ctx, stream, transport, fmt.Sprintf(
			`{"type":"response","id":%q,"command":"steer","success":false,"error":%q}`, steer.ID, refused,
		))
	}()

	// Assert the ordered refusal blocks both the reader and worker until acknowledged.
	event := nextSteerEvent(t, ctx, events)
	require.Equal(t, uc.SteeringRefused, event.Kind)
	require.Equal(t, grant.ItemID, event.ItemID)
	require.Equal(t, grant.AttemptID, event.AttemptID)
	require.Equal(t, grant.HandleEpoch, event.HandleEpoch)
	require.EqualError(t, event.Cause, refused)
	require.Empty(t, observed)
	require.Empty(t, result)
	event.Ack <- nil
	require.NoError(t, <-observed)
	if !stopping {
		require.EqualError(t, <-result, refused)
	}
	require.Empty(t, frames)
}

// TestSteerAmbiguousCleanup waits for both acknowledgments before resolving an unclear delivery.
func TestSteerAmbiguousCleanup(t *testing.T) {
	t.Parallel()
	// Arrange a granted correction with a ready target.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transport, stream, frames, events := steerWire(t, ctx)
	result := make(chan error, 1)
	go func() { result <- transport.Steer(ctx, wireCorrection(), nil) }()
	state := nextSteerFrame(t, ctx, frames)
	require.Equal(t, framing.CommandGetState, state.Type)
	require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(state.ID, false, 0)))
	grant := nextSteerEvent(t, ctx, events)
	require.Equal(t, uc.TurnEffect, grant.Kind)
	grant.Ack <- nil
	steer := nextSteerFrame(t, ctx, frames)
	require.Equal(t, commandSteer, steer.Type)

	// Act on an insertion which cannot be matched to this correction.
	require.NoError(t, consumeSteerRecord(ctx, stream, transport,
		`{"type":"queue_update","steering":["other input"],"followUp":[]}`))
	// Assert cleanup cannot race the unfinished native command.
	require.Empty(t, frames)
	require.Empty(t, events)
	require.NoError(t, consumeSteerRecord(ctx, stream, transport, fmt.Sprintf(
		`{"type":"response","id":%q,"command":"steer","success":true,"data":{"disposition":"queued"}}`, steer.ID,
	)))
	cleanup := nextSteerFrame(t, ctx, frames)
	require.Equal(t, clearQueue, cleanup.Type)
	require.Empty(t, events)

	// Act on native clearance of the queue, then assert ordered uncertainty for the original correction.
	observed := make(chan error, 1)
	go func() {
		observed <- consumeSteerRecord(ctx, stream, transport, fmt.Sprintf(
			`{"type":"response","id":%q,"command":"clear_queue","success":true}`, cleanup.ID,
		))
	}()
	event := nextSteerEvent(t, ctx, events)
	require.Equal(t, uc.SteeringUncertain, event.Kind)
	require.Equal(t, grant.ItemID, event.ItemID)
	require.Equal(t, grant.AttemptID, event.AttemptID)
	require.ErrorIs(t, event.Cause, errSteeringAmbiguous)
	require.Empty(t, result)
	event.Ack <- nil
	require.NoError(t, <-observed)
	require.ErrorIs(t, <-result, errSteeringAmbiguous)
}

// TestSteerReadinessCancel stops read-only polling when the actor cancels the unsent correction.
func TestSteerReadinessCancel(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"stop", "target closed"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			// Arrange a live target with an occupied queue, then leave a recheck unanswered.
			ctx, finish := context.WithTimeout(t.Context(), 5*time.Second)
			defer finish()
			transport, stream, frames, events := steerWire(t, ctx)
			job, cancel := context.WithCancel(ctx)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- transport.Steer(job, wireCorrection(), nil) }()
			first := nextSteerFrame(t, ctx, frames)
			require.Equal(t, framing.CommandGetState, first.Type)
			require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(first.ID, false, 1)))
			recheck := nextSteerFrame(t, ctx, frames)
			require.Equal(t, framing.CommandGetState, recheck.Type)

			// Act as the actor: cancel on Stop or on the ordered closure of the original target.
			if reason == "target closed" {
				settle := make(chan error, 1)
				go func() {
					settle <- consumeSteerRecord(ctx, stream, transport, `{"type":"agent_settled","aborted":false}`)
				}()
				closed := nextSteerEvent(t, ctx, events)
				require.Equal(t, uc.TargetClosed, closed.Kind)
				cancel()
				closed.Ack <- nil
				require.Equal(t, uc.TurnSettled, nextSteerEvent(t, ctx, events).Kind)
				require.NoError(t, <-settle)
			} else {
				cancel()
			}
			// Assert no grant or write occurs even if the late recheck says ready.
			require.ErrorIs(t, <-result, context.Canceled)
			require.NoError(t, consumeSteerRecord(ctx, stream, transport, steerState(recheck.ID, false, 0)))
			require.Empty(t, events)
			require.Empty(t, frames)
		})
	}
}

// steerWire exposes wire commands from a real process pipe and uses the managed reader for responses.
func steerWire(t *testing.T, ctx context.Context) (*Transport, *Stream, <-chan framing.Command, <-chan uc.DriverEvent) {
	t.Helper()
	process, err := proc.StartProcess(ctx, "test", "RPC", "cat", "", nil, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = process.Close() })
	frames := make(chan framing.Command, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for line, readErr := range common.StdoutLines(process.Output) {
			if readErr != nil {
				return
			}
			var command framing.Command
			if json.Unmarshal(line, &command) == nil {
				select {
				case frames <- command:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	events := make(chan uc.DriverEvent, 4)
	transport := NewTransport(process, readerDone, 41, false, events)
	transport.Attach(launch.Extension{
		ID:          "wire-session",
		Nonce:       "",
		WakeCommand: "",
	}, "", true)
	transport.managed.caps.Steer = true
	transport.managed.caps.Revision = 1
	transport.managed.caps.Effective = mo.Some(chat.Selection{
		Model:    "test/model",
		Thinking: "off",
	})
	stream := NewStream(SettlementCallbacks{
		Reset:       nil,
		AdvanceTurn: nil,
		Observe:     nil,
		Settle:      func(*bool) SettlementResult { return SettlementResult{} },
	})
	stream.active, stream.turn.attempt = true, 9
	return transport, stream, frames, events
}

// wireCorrection targets the preflight snapshot installed by steerWire.
func wireCorrection() chat.Action {
	return chat.Action{
		ID:                 "correction",
		Kind:               chat.Steer,
		Text:               "check Linux",
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		AttemptID:          9,
		CapabilityRevision: 1,
	}
}

// consumeSteerRecord sends one peer record through the ordered managed reader path.
func consumeSteerRecord(ctx context.Context, stream *Stream, transport *Transport, text string) error {
	line := []byte(text)
	record, _ := framing.DecodeEnvelope(line)
	return stream.Consume(ctx, transport, line, record, func(ctx context.Context, s *Stream, e framing.Envelope) error {
		return s.ObserveRecord(ctx, transport, e)
	})
}

// steerState describes the same streaming native reply with variable readiness.
func steerState(id string, compacting bool, pending int) string {
	const response = `{"type":"response","id":%q,"command":"get_state","success":true,"data":` +
		`{"sessionId":"wire-session","isStreaming":true,"isCompacting":%t,"pendingMessageCount":%d,` +
		`"model":{"provider":"test","id":"model"},"thinkingLevel":"off"}}`
	return fmt.Sprintf(response, id, compacting, pending)
}

// nextSteerFrame waits for a native command or reports the missing frame at the test deadline.
func nextSteerFrame(t *testing.T, ctx context.Context, frames <-chan framing.Command) framing.Command {
	t.Helper()
	select {
	case frame := <-frames:
		return frame
	case <-ctx.Done():
		t.Fatal("missing Pi RPC command", ctx.Err())
		return framing.Command{}
	}
}

// nextSteerEvent waits for the next observed boundary, not for incidental timing.
func nextSteerEvent(t *testing.T, ctx context.Context, events <-chan uc.DriverEvent) uc.DriverEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-ctx.Done():
		t.Fatal("missing Pi driver event", ctx.Err())
		return uc.DriverEvent{}
	}
}

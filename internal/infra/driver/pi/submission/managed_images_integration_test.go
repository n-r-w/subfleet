//go:build integration

package submission

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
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

// TestPiLargeImageFrame checks a large image reaches the wire as one intact RPC command.
func TestPiLargeImageFrame(t *testing.T) {
	t.Parallel()
	// Arrange a real transport pipe and an image whose base64 encoding exceeds 16 MiB.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	transport := NewTransport(&proc.Process{
		Input:      w,
		Output:     nil,
		LaunchedAt: time.Time{},
	}, nil, 1, false, nil)
	require.NoError(t, r.SetReadDeadline(time.Now().Add(5*time.Second)))
	call, err := newRPCCall(framing.CommandPrompt, "inspect", "", "")
	require.NoError(t, err)
	var model nativeModel
	model.Input = []string{"image"}
	var caps chat.Capabilities
	caps.Effective = mo.Some(chat.Selection{
		Model:    model.name(),
		Thinking: "",
	})
	caps.Images = map[string]chat.ImageLimits{
		model.name(): {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
	}
	data := bytes.Repeat([]byte{0xab}, 13<<20)
	metadata := chat.Image{
		ID:        "image",
		MediaType: "image/bmp",
		Size:      int64(len(data)),
		Width:     0,
		Height:    0,
	}
	images := []chat.ImageInput{{Image: metadata, Data: data}}

	// Act by attaching and dispatching the image to the pipe before a correlated acknowledgment.
	require.NoError(t, call.attach(images, caps, model))
	result := make(chan error, 1)
	go func() { result <- transport.request(ctx, call) }()
	for frame, readErr := range common.StdoutLines(r) {
		// Assert the peer receives the complete image without splitting or conversion.
		require.NoError(t, readErr)
		var received framing.Command
		require.NoError(t, json.Unmarshal(frame, &received))
		require.Equal(t, framing.CommandPrompt, received.Type)
		require.Equal(t, call.command.ID, received.ID)
		require.Len(t, received.Images, 1)
		require.Equal(t, call.command.Images[0].MIME, received.Images[0].MIME)
		require.True(t, bytes.Equal(data, received.Images[0].Data))
		call.reply <- nil
		break
	}
	require.NoError(t, <-result)
}

// TestSteerImageOmission orders an uncertain action before worker release and the next turn settlement.
func TestSteerImageOmission(t *testing.T) {
	t.Parallel()
	// Arrange a real stream dispatcher and an already accepted managed turn with a pending steer.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan uc.DriverEvent, 3)
	transport := NewTransport(nil, nil, 17, false, events)
	transport.Attach(launch.Extension{
		ID:          "",
		Nonce:       "nonce",
		WakeCommand: "",
	}, "", true)
	stream := NewStream(SettlementCallbacks{
		Reset:       nil,
		AdvanceTurn: nil,
		Observe:     nil,
		Settle:      func(*bool) SettlementResult { return SettlementResult{} },
	})
	stream.active, stream.turn.attempt = true, 9
	call, err := newRPCCall(commandSteer, "inspect this", "", "")
	require.NoError(t, err)
	call.command.Images = []framing.Image{{Type: "image", MIME: "image/svg+xml", Data: []byte("<svg/>")}}
	call.steer = &managedSteer{
		ackSeen:    false,
		dimensions: []imageDimensions{{}},
		skill:      nativeCommand{},
		operation:  "inspect",
		omission:   nil,
		delivery: steeringDelivery{
			id:           call.command.ID,
			attemptID:    9,
			text:         "",
			phase:        queueAwaitingInsertion,
			acknowledged: false,
		},
		done: make(chan error, 1),
	}
	transport.managed.steer.Store(call)
	const omission = "[Image omitted: could not be converted to a supported inline image format.]"
	feed := func(line string) error {
		record, _ := framing.DecodeEnvelope([]byte(line))
		return stream.Consume(ctx, transport, []byte(line), record,
			func(ctx context.Context, s *Stream, r framing.Envelope) error {
				return s.ObserveRecord(ctx, transport, r)
			})
	}
	require.NoError(t, feed(`{"type":"queue_update","steering":["inspect this"],"followUp":[]}`))
	require.NoError(
		t,
		feed(
			fmt.Sprintf(`{"type":"response","id":%q,"success":true,"data":{"disposition":"queued"}}`, call.command.ID),
		),
	)
	require.NoError(t, <-call.reply)

	// Act on an intermediate run end and the coordinator parking for background work.
	require.NoError(t, feed(`{"type":"agent_end","messages":[]}`))
	require.NoError(t, feed(`{"type":"extension_ui_request","method":"notify","message":`+
		`"{\"type\":\"progress\",\"nonce\":\"nonce\",\"waiting\":true,\"subagents\":1,\"commands\":0}"}`))
	// Assert the same attempt still receives background progress, without closure or Steer proof.
	select {
	case progress := <-events:
		require.Equal(t, uc.BackgroundProgressChanged, progress.Kind)
		require.Equal(t, int64(9), progress.AttemptID)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Empty(t, events)
	require.Empty(t, call.steer.done)
	require.NoError(t, feed(`{"type":"queue_update","steering":[],"followUp":[]}`))

	// Act by consuming the partial user echo immediately followed by settlement.
	result := make(chan error, 1)
	go func() {
		if observeErr := feed(
			fmt.Sprintf(
				`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":%q}]}}`,
				"inspect this\n\n"+omission,
			),
		); observeErr != nil {
			result <- observeErr
			return
		}
		result <- feed(`{"type":"agent_settled","aborted":false}`)
	}()

	// Assert the uncertainty barrier blocks the reader and worker, then allows healthy settlement.
	select {
	case event := <-events:
		require.Equal(t, uc.SteeringUncertain, event.Kind)
		require.Equal(t, uint64(17), event.HandleEpoch)
		require.Equal(t, int64(9), event.AttemptID)
		require.Equal(t, "inspect", event.ItemID)
		require.EqualError(t, event.Cause, omission)
		require.Empty(t, call.steer.done)
		event.Ack <- nil
	case err := <-result:
		t.Fatalf("reader reached settlement without the uncertainty barrier: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, <-call.steer.done)
	select {
	case closed := <-events:
		require.Equal(t, uc.TargetClosed, closed.Kind)
		require.Equal(t, int64(9), closed.AttemptID)
		require.Equal(t, uint64(17), closed.HandleEpoch)
		closed.Ack <- nil
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	settlement := <-events
	require.Equal(t, uc.TurnSettled, settlement.Kind)
	require.NoError(t, <-result)
	require.Empty(t, events)
}

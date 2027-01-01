//go:build integration

package submission

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedLargeImage forwards a large attachment through both Codex paths and preserves native refusals.
func TestManagedLargeImage(t *testing.T) {
	t.Parallel()
	for _, method := range []string{framing.TurnStart, framing.TurnSteer} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			checkLargeImageExchange(t, method)
		})
	}
}

// checkLargeImageExchange inspects the actual JSON-RPC write and the resulting correlated refusal.
func checkLargeImageExchange(t *testing.T, method string) {
	t.Helper()

	// Arrange a native pipe, an externally supplied refusal, and a large WebP attachment.
	const imageMIME = "image/webp"
	const attemptID = 5
	thread := "thread"
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	var wire bytes.Buffer
	readDone := make(chan error, 1)
	go func() {
		_, readErr := io.Copy(&wire, r)
		readDone <- readErr
	}()
	frames := make(chan framing.Envelope, 1)
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   jsontext.Value(`{"code":-32602,"message":"image/webp not accepted by this model","data":{"limit":"peer"}}`),
	}
	events := make(chan uc.DriverEvent)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observed := make(chan uc.DriverEvent, 3)
	go func() {
		for {
			select {
			case event := <-events:
				observed <- event
				if event.Ack != nil {
					event.Ack <- nil
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	state := State{
		Transport: &codexsession.Transport{
			Process: &proc.Process{
				Input:      w,
				Output:     nil,
				LaunchedAt: time.Time{},
			},
			Frames:        frames,
			ReadScanErr:   nil,
			AnswerRequest: nil,
			OnLoss:        nil,
			OnUsage:       nil,
			OnRateLimits:  nil,
		},
		Guidance:  Guidance{},
		Plan:      launch.Snapshot{},
		Request:   uc.LaunchRequest{},
		Events:    events,
		Thread:    &thread,
		Seen:      nil,
		Uncertain: nil,
		Loss:      nil,
		Drained:   nil,
		Acquire:   nil,
		Callbacks: TurnCallbacks{
			ActiveTurnID: func() string {
				if method == framing.TurnSteer {
					return "active-turn"
				}
				return ""
			},
			StartTurn:        nil,
			StartManagedTurn: nil,
			MarkPartitioned:  nil,
			MarkTerminalOnly: nil,
			AdvanceSegment:   nil,
			ClearTurn:        nil,
			Observe:          nil,
		},
	}
	data := bytes.Repeat([]byte{0x19, 0x7d, 0xe0}, (4<<20)+1)
	image := chat.Image{
		ID:        "image",
		MediaType: imageMIME,
		Size:      int64(len(data)),
		Width:     0,
		Height:    0,
	}
	images := []chat.ImageInput{{Image: image, Data: data}}

	// Act by submitting the attachment on the chosen managed path.
	if method == framing.TurnStart {
		err = state.SubmitManaged(ctx, ctx, uc.Input{
			AttemptID: attemptID,
			Text:      "",
			Frozen:    "",
			Context:   "",
			Images:    images,
			Trailing:  nil,
		})
	} else {
		err = state.Steer(ctx, ctx, chat.Action{
			AttemptID:          attemptID,
			CapabilityRevision: 0,
			Binding:            mo.None[chat.PromptBinding](),
			ID:                 "action",
			Kind:               chat.Steer,
			Text:               "",
			Images:             []chat.Image{image},
		}, images, attemptID)
	}
	require.NoError(t, w.Close())
	require.NoError(t, <-readDone)

	// Assert the native request contains the original data URI and the refusal retains the peer's details.
	require.Greater(t, wire.Len(), 16<<20, "request did not reach the peer: %v", err)
	var request struct {
		Method string `json:"method"`
		Params struct {
			Input []inputPart `json:"input"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal(wire.Bytes(), &request))
	require.Equal(t, method, request.Method)
	require.Len(t, request.Params.Input, 1)
	encoded, ok := strings.CutPrefix(request.Params.Input[0].URL, "data:"+imageMIME+";base64,")
	require.True(t, ok, "image MIME was not preserved")
	decoded, decodeErr := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, decodeErr)
	require.True(t, bytes.Equal(data, decoded), "attachment bytes changed")
	var refusal uc.RefusalError
	require.ErrorAs(t, err, &refusal)
	var native framing.RPCError
	require.ErrorAs(t, refusal, &native)
	require.Equal(t, "image/webp not accepted by this model", native.Message)
	require.JSONEq(t, `{"limit":"peer"}`, string(native.Data))
	require.ErrorContains(t, refusal, native.Message+"\n"+string(native.Data))
	if method == framing.TurnSteer {
		require.Len(t, observed, 2, "refusal must already be published when the worker returns")
		require.Equal(t, uc.TurnEffect, (<-observed).Kind)
		event := <-observed
		require.Equal(t, uc.SteeringRefused, event.Kind)
		require.EqualValues(t, attemptID, event.AttemptID)
		require.Equal(t, "action", event.ItemID)
		require.ErrorIs(t, err, event.Cause)
	}
}

//go:build integration

package submission

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"os"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedSteeringEchoOrders verifies only a matching user item settles delivery, on either side of the response.
func TestManagedSteeringEchoOrders(t *testing.T) {
	t.Parallel()
	t.Run("acknowledgment before echo", func(t *testing.T) {
		t.Parallel()
		checkManagedSteeringEcho(t, false)
	})
	t.Run("echo before refusal", func(t *testing.T) {
		t.Parallel()
		checkManagedSteeringEcho(t, true)
	})
}

// checkManagedSteeringEcho drives a native request and derives the echo from its wire identity and content.
func checkManagedSteeringEcho(t *testing.T, echoFirst bool) {
	t.Helper()

	// Arrange a native pipe and a collector that acknowledges the driver's ordered events.
	const turn, attemptID, epoch = "turn", 13, 4
	thread := "thread"
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	frames := make(chan framing.Envelope, 2)
	events := make(chan uc.DriverEvent)
	observed := make(chan uc.DriverEvent, 3)
	go func() {
		for {
			select {
			case event := <-events:
				observed <- event
				event.Ack <- nil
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
		Guidance: Guidance{},
		Plan:     launch.Snapshot{},
		Request: uc.LaunchRequest{
			Epoch:        epoch,
			ID:           "",
			PhysicalCWD:  "",
			Agent:        "",
			Depth:        0,
			AttemptID:    0,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Events:    events,
		Thread:    &thread,
		Seen:      nil,
		Uncertain: nil,
		Loss:      nil,
		Drained:   nil,
		Acquire:   nil,
		Callbacks: TurnCallbacks{
			ActiveTurnID:     func() string { return turn },
			StartTurn:        nil,
			StartManagedTurn: nil,
			MarkPartitioned:  nil,
			MarkTerminalOnly: nil,
			AdvanceSegment:   nil,
			ClearTurn:        nil,
			Observe:          nil,
		},
	}
	observe := func(ctx context.Context, frame framing.Envelope) error {
		return state.ObserveGuidance(ctx, frame, func(ctx context.Context, event uc.DriverEvent) error {
			return event.Publish(ctx, events)
		})
	}
	state.Callbacks.Observe = observe
	const operation = "adjustment"
	action := chat.Action{
		AttemptID:          attemptID,
		CapabilityRevision: 0,
		Binding:            mo.None[chat.PromptBinding](),
		ID:                 operation,
		Kind:               chat.Steer,
		Text:               "same turn",
		Images:             nil,
	}

	// Act by sending the correction and constructing a correlated peer echo from its actual request.
	result := make(chan error, 1)
	go func() { result <- state.Steer(ctx, ctx, action, nil, attemptID) }()
	require.NoError(t, r.SetReadDeadline(time.Now().Add(5*time.Second)))
	line, err := bufio.NewReader(r).ReadBytes('\n')
	require.NoError(t, err)
	var request framing.Envelope
	require.NoError(t, json.Unmarshal(line, &request))
	var params struct {
		Thread  string      `json:"threadId"`
		Turn    string      `json:"expectedTurnId"`
		Client  string      `json:"clientUserMessageId"`
		Content []inputPart `json:"input"`
	}
	require.NoError(t, json.Unmarshal(request.Params, &params))
	const userType = "userMessage"
	payload, err := json.Marshal(map[string]any{
		"threadId": params.Thread,
		"turnId":   params.Turn,
		"item": map[string]any{
			"type":     userType,
			"id":       "user-item",
			"clientId": params.Client,
			"content":  params.Content,
		},
	})
	require.NoError(t, err)
	echo := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  framing.ItemStarted,
		Params:  payload,
		Result:  nil,
		Error:   nil,
	}
	response := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      request.ID,
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   nil,
	}

	// Assert the native request retained the existing thread and turn target.
	require.Equal(t, framing.TurnSteer, request.Method)
	require.Equal(t, thread, params.Thread)
	require.Equal(t, turn, params.Turn)
	require.NotEmpty(t, params.Client)
	require.Equal(t, uc.TurnEffect, (<-observed).Kind)

	// Act on the response and user item in the requested order.
	if echoFirst {
		frames <- echo
		response.Error = jsontext.Value(`{"code":-32602,"message":"late refusal"}`)
		frames <- response
		var refusal uc.RefusalError
		require.ErrorAs(t, <-result, &refusal)
	} else {
		response.Result = jsontext.Value(`{"turnId":"turn"}`)
		frames <- response
		require.NoError(t, <-result)
		require.Empty(t, observed, "the acknowledgment is not delivery proof")
		require.NoError(t, observe(ctx, echo))
	}

	// Assert the echo commits one delivery and is never superseded by the worker result.
	require.Len(t, observed, 1)
	delivered := <-observed
	require.Equal(t, uc.SteeringDelivered, delivered.Kind)
	require.Equal(t, operation, delivered.ItemID)
	require.EqualValues(t, attemptID, delivered.AttemptID)
	require.EqualValues(t, epoch, delivered.HandleEpoch)
}

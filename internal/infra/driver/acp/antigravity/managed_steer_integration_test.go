//go:build integration

package antigravity

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedSteerHandoverWithAntigravityProfile verifies open-buffer notices, resumable failures,
// fenced warning examples, and log-only session poison across managed ACP steering handover and drain.
func TestManagedSteerHandoverWithAntigravityProfile(t *testing.T) {
	t.Parallel()

	const (
		endTurnResult   = `{"stopReason":"end_turn"}`
		cancelledResult = `{"stopReason":"` + submission.StopReasonCancelled + `"}`
		messageChunk    = "agent_message_chunk"
		thoughtChunk    = "agent_thought_chunk"
	)

	t.Run("open poisoned warning prevents promotion and retires session", func(t *testing.T) {
		t.Parallel()

		// Arrange a real Antigravity session, streaming coalescer, and managed submission state.
		var events []uc.DriverEvent
		st := newAntigravityManagedSteerState(t, "", &events)
		submitOriginalAndSteer(t, &st)

		// Act: stream normal prefix followed by an unclosed poisoned warning in the same text block.
		handleAgentChunk(&st, messageChunk, "Working on it\n")
		handleAgentChunk(&st, messageChunk, "⚠ agent executor error: INVALID_THINKING_SIGNATURE")
		handled, _, err := st.HandleResponse(t.Context(), agyPromptResponse("1", endTurnResult))
		require.NoError(t, err)
		require.True(t, handled)

		// Assert promotion is declined and TargetClosed fires.
		require.True(t, st.InFlight())
		require.Equal(t, uc.TargetClosed, events[len(events)-1].Kind)
		require.False(t, hasDriverEvent(events, uc.SteeringDelivered))

		// Act: drain the canceled correction.
		handled, _, err = st.HandleResponse(t.Context(), agyPromptResponse("2", cancelledResult))
		require.NoError(t, err)
		require.True(t, handled)
		require.False(t, st.InFlight())

		// Assert settlement preserves NonResumable session loss rather than treating the turn as stopped.
		settled := lastSettledResult(t, events)
		require.True(t, settled.NonResumable)
		require.False(t, settled.Stopped)
		require.ErrorContains(t, settled.Failure, poisonedThinkingSignature)
	})

	t.Run("recognized resumable failure prevents promotion", func(t *testing.T) {
		t.Parallel()

		// Arrange a real Antigravity session and close a block carrying a resumable quota failure.
		var events []uc.DriverEvent
		st := newAntigravityManagedSteerState(t, "", &events)
		submitOriginalAndSteer(t, &st)
		handleAgentChunk(&st, messageChunk, "⚠ Individual quota reached")
		// A thinking chunk closes the preceding text block into the block filter.
		handleAgentChunk(&st, thoughtChunk, "checking")

		// Act: original returns nominal end_turn while steer is in flight, then steer drains canceled.
		handled, _, err := st.HandleResponse(t.Context(), agyPromptResponse("1", endTurnResult))
		require.NoError(t, err)
		require.True(t, handled)
		require.Equal(t, uc.TargetClosed, events[len(events)-1].Kind)
		require.False(t, hasDriverEvent(events, uc.SteeringDelivered))

		handled, _, err = st.HandleResponse(t.Context(), agyPromptResponse("2", cancelledResult))
		require.NoError(t, err)
		require.True(t, handled)
		require.False(t, st.InFlight())

		// Assert settlement preserves the resumable quota failure.
		settled := lastSettledResult(t, events)
		require.False(t, settled.NonResumable)
		require.False(t, settled.Stopped)
		require.ErrorContains(t, settled.Failure, "Individual quota reached")
	})

	t.Run("fenced warning example in open block still promotes cleanly", func(t *testing.T) {
		t.Parallel()

		// Arrange a real Antigravity session with a fenced code example of a poison warning in an open block.
		var events []uc.DriverEvent
		st := newAntigravityManagedSteerState(t, "", &events)
		submitOriginalAndSteer(t, &st)
		handleAgentChunk(
			&st,
			messageChunk,
			"Example:\n```text\n⚠ agent executor error: INVALID_THINKING_SIGNATURE\n```",
		)

		// Act: original returns end_turn, then promoted steer adds prose and finishes cleanly.
		handled, _, err := st.HandleResponse(t.Context(), agyPromptResponse("1", endTurnResult))
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, st.InFlight())
		require.Equal(t, uc.SteeringDelivered, events[len(events)-1].Kind)

		handleAgentChunk(&st, messageChunk, "\nContinuation.")
		handled, _, err = st.HandleResponse(t.Context(), agyPromptResponse("2", endTurnResult))
		require.NoError(t, err)
		require.True(t, handled)
		require.False(t, st.InFlight())

		// Assert clean settlement keeps the contiguous fenced example and continuation text.
		settled := lastSettledResult(t, events)
		require.NoError(t, settled.Failure)
		require.False(t, settled.NonResumable)
		require.Contains(t, settled.Response, "INVALID_THINKING_SIGNATURE")
		require.Contains(t, settled.Response, "Continuation.")
	})

	for _, tc := range []struct {
		name           string
		canceling      bool
		originalResult string
	}{
		{name: "log-only poison survives late prose during drain", canceling: false, originalResult: endTurnResult},
		{name: "log-only poison survives Stop cancel drain and late prose", canceling: true, originalResult: cancelledResult},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a real Antigravity session backed by a private diagnostic log file.
			logPath := filepath.Join(t.TempDir(), "agy.log")
			require.NoError(t, os.WriteFile(logPath, nil, 0o600))
			var events []uc.DriverEvent
			st := newAntigravityManagedSteerState(t, logPath, &events)
			submitOriginalAndSteer(t, &st)
			if tc.canceling {
				st.BeginCancel()
			}

			// Act: emit thinking progress (no text), record log poison, resolve original, stream late prose, then drain steer.
			handleAgentChunk(&st, thoughtChunk, "planning")
			require.NoError(
				t,
				os.WriteFile(logPath, []byte("ERROR: INVALID_THINKING_SIGNATURE in trajectory\n"), 0o600),
			)
			handled, _, err := st.HandleResponse(t.Context(), agyPromptResponse("1", tc.originalResult))
			require.NoError(t, err)
			require.True(t, handled)
			require.Equal(t, uc.TargetClosed, events[len(events)-1].Kind)
			require.False(t, hasDriverEvent(events, uc.SteeringDelivered))

			handleAgentChunk(&st, messageChunk, "later text")
			handled, _, err = st.HandleResponse(t.Context(), agyPromptResponse("2", cancelledResult))
			require.NoError(t, err)
			require.True(t, handled)
			require.False(t, st.InFlight())

			// Assert the original log-only poison still governs settlement and retires the session.
			settled := lastSettledResult(t, events)
			require.True(t, settled.NonResumable)
			require.False(t, settled.Stopped)
			require.Empty(t, settled.Response)
			require.ErrorContains(t, settled.Failure, poisonedThinkingSignature)
		})
	}
}

// newAntigravityManagedSteerState wires a real Antigravity launchSession into updates.Coalescer and submission.State.
func newAntigravityManagedSteerState(t *testing.T, logPath string, events *[]uc.DriverEvent) submission.State {
	t.Helper()
	sess := &launchSession{
		ctx:           acp.LaunchContext{},
		logPath:       logPath,
		logCleanup:    nil,
		logOffset:     0,
		openLogOffset: 0,
		rawTexts:      nil,
		keptTexts:     nil,
		blockFences: fenceTracker{
			char:   0,
			length: 0,
		},
		verificationRetry:         defaultVerificationRetry(),
		lastTransientVerification: false,
	}
	coalescer := updates.NewCoalescer(nil, nil, sess.NewBlockFilter)
	coalescer.StreamChunks = true
	coalescer.StreamPrefix = sess.StreamPrefix
	var (
		nextID int64
		out    bytes.Buffer
	)
	return submission.State{
		Managed:          true,
		Epoch:            1,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     false,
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
		Emit: func(_ context.Context, ev uc.DriverEvent) error {
			*events = append(*events, ev)
			return nil
		},
		OnPromptResult: nil,
	}
}

// submitOriginalAndSteer submits one ordinary managed prompt and one concurrent steering correction.
func submitOriginalAndSteer(t *testing.T, st *submission.State) {
	t.Helper()
	const attemptID = 11
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", uc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: attemptID,
		Text:      "initial task",
		Frozen:    "",
		Context:   "",
	}, false))
	require.NoError(t, st.SteerManaged(t.Context(), "s1", chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "op-steer-1",
		Kind:               chat.Steer,
		Text:               "adjust",
		AttemptID:          attemptID,
		CapabilityRevision: 1,
	}, nil))
}

// handleAgentChunk feeds an ACP text or thought chunk notification into st.Coalescer.
func handleAgentChunk(st *submission.State, sessionUpdate, text string) {
	payload, err := jsontext.AppendQuote(nil, text)
	if err != nil {
		panic(err)
	}
	raw := jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"` + sessionUpdate +
			`","content":{"type":"text","text":` + string(payload) + `}}}`,
	)
	st.Coalescer.Handle(raw, true)
}

// agyPromptResponse constructs a correlated ACP session/prompt JSON-RPC response envelope.
func agyPromptResponse(id, result string) framing.Envelope {
	return framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value(id),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(result),
		Error:   nil,
	}
}

// hasDriverEvent reports whether events contains at least one event of kind.
func hasDriverEvent(events []uc.DriverEvent, kind uc.DriverEventKind) bool {
	for i := range events {
		if events[i].Kind == kind {
			return true
		}
	}
	return false
}

// lastSettledResult returns the settlement payload from the last TurnSettled event.
func lastSettledResult(t *testing.T, events []uc.DriverEvent) execution.Settlement {
	t.Helper()
	for _, ev := range slices.Backward(events) {
		if ev.Kind == uc.TurnSettled {
			return ev.Result.MustGet()
		}
	}
	t.Fatal("expected TurnSettled event")
	return execution.Settlement{}
}

//go:build !integration

package submission_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestSubmitFirstPromptAndRefusalWithoutSteering verifies first-prompt instructions and RefusalError when active.
func TestSubmitFirstPromptAndRefusalWithoutSteering(t *testing.T) {
	t.Parallel()

	// Arrange a submission state without steering support and with standing instructions.
	var buf bytes.Buffer
	var emitted []executionuc.DriverEvent
	var nextID int64
	st := submission.State{
		Epoch:            1,
		Managed:          false,
		SupportsSteering: false,
		Instructions:     "be concise",
		NativePrompt:     false,
		FirstPromptSent:  false,
		Coalescer:        updates.NewCoalescer(nil, nil, nil),
		Classify:         submission.StandardClassify,
		PlanRetry:        nil,
		BeforeTurn:       nil,
		NextID:           func() int64 { nextID++; return nextID },
		Write:            &buf,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
	}

	// Act by submitting the first prompt.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Images:    nil,
		AttemptID: 71,
		Text:      "hello",
		Context:   "",
	}, false))

	// Assert InputSent and TurnAccepted were emitted and <system_instructions> was prepended.
	require.True(t, st.Active())
	require.Len(t, emitted, 2)
	require.Equal(t, int64(71), emitted[0].AttemptID)
	require.Equal(t, int64(71), emitted[1].AttemptID)
	require.Equal(t, executionuc.InputSent, emitted[0].Kind)
	require.Equal(t, executionuc.TurnAccepted, emitted[1].Kind)
	require.Contains(t, buf.String(), "<system_instructions>\\nbe concise\\n</system_instructions>")

	// Act by submitting an overlapping prompt while active without steering.
	err := st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Images:    nil,
		AttemptID: 82,
		Text:      "overlap",
		Context:   "",
	}, false)

	// Assert RefusalError is returned and SubmissionRejected was emitted while turn stays active.
	require.Error(t, err)
	_, isRefusal := errors.AsType[executionuc.RefusalError](err)
	require.True(t, isRefusal)
	require.True(t, st.Active())
	require.Equal(t, executionuc.SubmissionRejected, emitted[len(emitted)-1].Kind)
	require.Equal(t, int64(82), emitted[len(emitted)-1].AttemptID)
	require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte{'\n'}))
}

// TestConcurrentSteeringLifecycle verifies SteeringQueued, SteeringDelivered, retired pre-steer RPC, and settlement.
func TestConcurrentSteeringLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a submission state with steering enabled.
	var buf bytes.Buffer
	var emitted []executionuc.DriverEvent
	var nextID int64
	st := submission.State{
		Epoch:            2,
		Managed:          false,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  false,
		Coalescer:        updates.NewCoalescer(nil, nil, nil),
		Classify:         submission.StandardClassify,
		PlanRetry:        nil,
		BeforeTurn:       nil,
		NextID:           func() int64 { nextID++; return nextID },
		Write:            &buf,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
	}

	// Act: submit turn 1 (id=1), queue steer (id=2), deliver on step boundary, retire id=1, settle id=2.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Images:    nil,
		AttemptID: 71,
		Text:      "turn1",
		Context:   "",
	}, false))
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Images:    nil,
		AttemptID: 82,
		Text:      "steer2",
		Context:   "",
	}, false))
	require.NoError(t, st.HandleStepBoundary(t.Context()))

	handled, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"` + submission.StopReasonCancelled + `"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.True(t, st.Active(), "superseded pre-steer RPC must not settle the steered turn")

	handled, retry, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.False(t, st.Active())

	// Assert exact event sequence.
	kinds := make([]executionuc.DriverEventKind, 0, len(emitted))
	for _, ev := range emitted {
		kinds = append(kinds, ev.Kind)
	}
	require.Equal(t, []executionuc.DriverEventKind{
		executionuc.InputSent,
		executionuc.TurnAccepted,
		executionuc.InputSent,
		executionuc.SteeringQueued,
		executionuc.SteeringDelivered,
		executionuc.TurnSettled,
	}, kinds)
	require.Equal(t, []int64{71, 71, 82, 82, 82, 0}, []int64{
		emitted[0].AttemptID, emitted[1].AttemptID, emitted[2].AttemptID,
		emitted[3].AttemptID, emitted[4].AttemptID, emitted[5].AttemptID,
	})
	require.Equal(t, 2, bytes.Count(buf.Bytes(), []byte{'\n'}))
}

// TestAsyncSteerErrorBeforeDelivery verifies diagnostic emission on async steer rejection while Turn 1 completes.
func TestAsyncSteerErrorBeforeDelivery(t *testing.T) {
	t.Parallel()

	// Arrange an active turn (id=1) with a queued steer (id=2).
	var buf bytes.Buffer
	var emitted []executionuc.DriverEvent
	var nextID int64
	st := submission.State{
		Epoch:            3,
		Managed:          false,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  true,
		Coalescer:        updates.NewCoalescer(nil, nil, nil),
		Classify: func(in submission.TurnInput) submission.TurnOutcome {
			out := submission.StandardClassify(in)
			out.Diagnostics = []string{"turn1-diag"}
			return out
		},
		PlanRetry:  nil,
		BeforeTurn: nil,
		NextID:     func() int64 { nextID++; return nextID },
		Write:      &buf,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
	}

	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Images:    nil,
		AttemptID: 71,
		Text:      "turn1",
		Context:   "",
	}, false))
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Images:    nil,
		AttemptID: 82,
		Text:      "steer2",
		Context:   "",
	}, false))

	// Act: steer RPC (id=2) fails asynchronously before SteeringDelivered.
	handled, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   jsontext.Value(`{"code":-32000,"message":"steer rejected"}`),
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.True(t, st.Active(), "original turn must remain active")

	// Assert the rejected steering RPC did not transfer permission ownership.
	require.NoError(t, st.AuthorizePermission(t.Context()))
	require.Equal(t, executionuc.TurnEffect, emitted[len(emitted)-1].Kind)
	require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)

	// Act: step boundary after cleared steer does not emit SteeringDelivered, then Turn 1 completes.
	require.NoError(t, st.HandleStepBoundary(t.Context()))
	handled, retry, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.False(t, st.Active())

	// Assert both diagnostics remain ordered around the permission request, before TurnSettled.
	require.Equal(t, executionuc.Output, emitted[len(emitted)-4].Kind)
	require.Equal(t, execution.Diagnostic, emitted[len(emitted)-4].Progress.MustGet().Kind)
	require.Contains(t, emitted[len(emitted)-4].Progress.MustGet().Text, "steer rejected")
	require.Equal(t, executionuc.Output, emitted[len(emitted)-2].Kind)
	require.Equal(t, "turn1-diag", emitted[len(emitted)-2].Progress.MustGet().Text)
	require.Equal(t, executionuc.TurnSettled, emitted[len(emitted)-1].Kind)
}

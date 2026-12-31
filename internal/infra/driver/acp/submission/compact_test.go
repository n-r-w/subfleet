//go:build !integration

package submission_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestCompactPrompt checks the bare exchange and its distinct failure classes.
func TestCompactPrompt(t *testing.T) {
	t.Parallel()
	failure := errors.New("test backend compaction failure")
	transport := errors.New("test lost stream")
	code := framing.MethodNotFoundCode
	rpcRefusal := framing.RPCError{
		Code:    &code,
		Message: "test method not found",
		Data:    nil,
	}
	invalidParams, internalError := -32602, -32603
	invalidParamsRPC := framing.RPCError{
		Code:    &invalidParams,
		Message: "test invalid params",
		Data:    nil,
	}
	internalRPC := framing.RPCError{
		Code:    &internalError,
		Message: "test internal error",
		Data:    nil,
	}
	// Keep the classified diagnostic independent of the wire error's refusal code.
	enriched := errors.New("test enriched compaction diagnostic")
	for _, tc := range []struct {
		name, stop        string
		rpcError, failure error
		poisoned, refusal bool
	}{
		{name: "success", stop: submission.StopReasonEndTurn, rpcError: nil, failure: nil, poisoned: false, refusal: false},
		{
			name: "text refusal", stop: submission.StopReasonEndTurn, rpcError: nil,
			failure: failure, poisoned: false, refusal: true,
		},
		{
			name: "poisoned", stop: submission.StopReasonEndTurn, rpcError: nil,
			failure: failure, poisoned: true, refusal: false,
		},
		{
			name: "canceled", stop: submission.StopReasonCancelled, rpcError: nil,
			failure: nil, poisoned: false, refusal: true,
		},
		{name: "RPC refusal", stop: "", rpcError: rpcRefusal, failure: nil, poisoned: false, refusal: true},
		{name: "invalid params refusal", stop: "", rpcError: invalidParamsRPC, failure: nil, poisoned: false, refusal: true},
		{
			name: "enriched invalid params refusal", stop: "", rpcError: invalidParamsRPC,
			failure: enriched, poisoned: false, refusal: true,
		},
		{
			name: "enriched internal error", stop: "", rpcError: internalRPC,
			failure: enriched, poisoned: false, refusal: false,
		},
		{
			name: "poisoned invalid params", stop: "", rpcError: invalidParamsRPC,
			failure: failure, poisoned: true, refusal: false,
		},
		{
			name: "poisoned internal error", stop: "", rpcError: internalRPC,
			failure: failure, poisoned: true, refusal: false,
		},
		{name: "transport", stop: "", rpcError: transport, failure: nil, poisoned: false, refusal: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a native exchange on a session with standing instructions.
			st := submission.State{
				Epoch:            1,
				Managed:          true,
				SupportsSteering: false,
				Instructions:     "standing guidance",
				NativePrompt:     false,
				FirstPromptSent:  false,
				Coalescer:        updates.NewCoalescer(nil, nil, nil),
				Classify:         submission.StandardClassify,
				PlanRetry:        nil,
				BeforeTurn:       func() {},
				CloseOpenBlock:   nil,
				NextID:           nil,
				Write:            nil,
				Emit:             nil,
				OnPromptResult:   nil,
			}
			const notice = "pending assistant text"
			called := false
			call := func(ctx context.Context, method string, params any) (jsontext.Value, error) {
				called = true
				require.Equal(t, t.Context(), ctx)
				require.Equal(t, framing.MethodSessionPrompt, method)
				raw, err := json.Marshal(params)
				require.NoError(t, err)
				require.JSONEq(t, `{"sessionId":"one","prompt":[{"type":"text","text":"/compact"}]}`, string(raw))
				st.Coalescer.Handle(
					jsontext.Value(`{"sessionId":"one","update":{"sessionUpdate":"agent_message_chunk",`+
						`"content":{"type":"text","text":"`+notice+`"}}}`),
					true,
				)
				return jsontext.Value(`{"stopReason":"` + tc.stop + `"}`), tc.rpcError
			}
			classify := func(in submission.TurnInput) submission.TurnOutcome {
				require.Equal(t, tc.stop, in.StopReason)
				require.Equal(t, tc.rpcError, in.RPCError)
				require.Equal(t, notice, in.AccumulatedText)
				return submission.TurnOutcome{
					Response:     "",
					Failure:      tc.failure,
					Stopped:      false,
					NonResumable: tc.poisoned,
					Diagnostics:  nil,
				}
			}

			// Act by running compaction with the supplied classifier.
			poisoned, err := st.Compact(t.Context(), call, "one", "/compact", classify)

			// Assert the native exchange and treatment of refusals, session loss, and transport errors.
			require.True(t, called)
			require.Equal(t, tc.poisoned, poisoned)
			_, refusal := errors.AsType[executionuc.RefusalError](err)
			require.Equal(t, tc.refusal, refusal)
			if tc.failure != nil {
				require.ErrorIs(t, err, tc.failure)
				if !tc.refusal {
					require.Equal(t, tc.failure, err)
				}
			} else if tc.rpcError != nil {
				require.ErrorContains(t, err, tc.rpcError.Error())
			} else if !tc.refusal {
				require.NoError(t, err)
			}
			require.False(t, st.Active())
		})
	}
}

//go:build !integration

package session

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestModelDiagnosticEmptyProofAndCredentials verifies empty-proof safety and secret redaction across diagnostics.
func TestModelDiagnosticEmptyProofAndCredentials(t *testing.T) {
	t.Parallel()

	// Arrange an RPC error echoing proof, env secrets, bearer tokens, and non-secret paths.
	code := -32000
	rpcErr := fmt.Errorf("request Codex model/list: %w", framing.RPCError{
		Code:    &code,
		Message: "gateway rejected Bearer live-bearer-123 with key env-secret-val",
		Data: jsontext.Value(
			`{"authorization":"Bearer json-bearer-456","api_key":"inline-api-key","home":"/tmp/codex-home"}`,
		),
	})
	snapshot := launch.Snapshot{
		Executable: "",
		ExtraArgs:  nil,
		Env: map[string]string{
			"OPENAI_API_KEY": "env-secret-val",
			"CODEX_HOME":     "/tmp/codex-home",
		},
		Mode:         "",
		Model:        "",
		Effort:       "",
		Instructions: "",
	}
	plan := launch.Plan{
		Snapshot:       snapshot,
		Proof:          "",
		Bridge:         mo.None[launch.Bridge](),
		LaunchOverride: mo.None[chat.Selection](),
	}

	// Act by redacting without a launch proof and again with a non-empty launch proof.
	withoutProof := modelDiagnostic(rpcErr, plan)
	plan.Proof = "proof-xyz"
	withProof := modelDiagnostic(errors.New("bridge token proof-xyz failed"), plan)

	// Assert empty proof does not corrupt text while all secrets and credentials are redacted.
	require.Contains(t, withoutProof, "gateway rejected")
	require.Contains(t, withoutProof, "/tmp/codex-home")
	require.NotContains(t, withoutProof, "live-bearer-123")
	require.NotContains(t, withoutProof, "json-bearer-456")
	require.NotContains(t, withoutProof, "inline-api-key")
	require.NotContains(t, withoutProof, "env-secret-val")
	require.NotContains(t, withProof, "proof-xyz")
	require.Contains(t, withProof, "[redacted]")
}

// TestSanitizeErrorPreservesContextSentinels verifies redacted errors preserve context sentinels safely.
func TestSanitizeErrorPreservesContextSentinels(t *testing.T) {
	t.Parallel()

	// Arrange canceled and timed-out errors containing secret env values and bearer tokens.
	env := map[string]string{"GATEWAY_TOKEN": "super-secret-token"}
	canceledErr := fmt.Errorf("probe failed super-secret-token Bearer raw-tok: %w", context.Canceled)
	deadlineErr := fmt.Errorf("probe timeout super-secret-token: %w", context.DeadlineExceeded)

	// Act by sanitizing both errors.
	gotCanceled := SanitizeError(canceledErr, "", env)
	gotDeadline := SanitizeError(deadlineErr, "", env)

	// Assert context sentinels match while no raw secret survives in Error or Unwrap.
	require.ErrorIs(t, gotCanceled, context.Canceled)
	require.NotContains(t, gotCanceled.Error(), "super-secret-token")
	require.NotContains(t, gotCanceled.Error(), "raw-tok")
	require.NoError(t, errors.Unwrap(gotCanceled))

	require.ErrorIs(t, gotDeadline, context.DeadlineExceeded)
	require.NotContains(t, gotDeadline.Error(), "super-secret-token")
	require.NoError(t, errors.Unwrap(gotDeadline))
}

// TestIsSelectionRejectionRPCError verifies selection-rejection classification excludes non-selection faults.
func TestIsSelectionRejectionRPCError(t *testing.T) {
	t.Parallel()

	// Arrange representative RPC and non-RPC errors.
	invalidParams := -32602
	methodNotFound := framing.MethodNotFound
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "unsupported model message",
			err: framing.RPCError{
				Code:    &invalidParams,
				Message: "unsupported model: retired-model",
				Data:    nil,
			},
			want: true,
		},
		{
			name: "invalid reasoning effort in data",
			err: framing.RPCError{
				Code:    &invalidParams,
				Message: "invalid params",
				Data:    jsontext.Value(`{"field":"model_reasoning_effort","reason":"unknown"}`),
			},
			want: true,
		},
		{
			name: "method not found is not selection rejection",
			err: framing.RPCError{
				Code:    &methodNotFound,
				Message: "model method not found",
				Data:    nil,
			},
			want: false,
		},
		{
			name: "auth failure mentioning model is excluded",
			err: framing.RPCError{
				Code:    &invalidParams,
				Message: "unauthorized access to model gpt-5.4",
				Data:    nil,
			},
			want: false,
		},
		{
			name: "sandbox failure is excluded",
			err: framing.RPCError{
				Code:    &invalidParams,
				Message: "unsupported sandbox mode for model",
				Data:    nil,
			},
			want: false,
		},
		{
			name: "cwd failure is excluded",
			err: framing.RPCError{
				Code:    &invalidParams,
				Message: "invalid cwd path",
				Data:    nil,
			},
			want: false,
		},
		{
			name: "non-rpc error is excluded",
			err:  errors.New("unsupported model transport EOF"),
			want: false,
		},
	}

	// Act and assert each classification case.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, isSelectionRejectionRPCError(tc.err))
		})
	}
}

// TestSelectUnsupportedAndConfirmsFastPath verifies unsupported choices fail and empty thinking confirms natively.
func TestSelectUnsupportedAndConfirmsFastPath(t *testing.T) {
	t.Parallel()

	// Arrange a transport whose current capabilities already have gpt-5.4 active with medium thinking.
	transport := Transport{
		Process:             nil,
		Frames:              nil,
		ReadScanErr:         nil,
		AnswerRequest:       nil,
		OnLoss:              nil,
		OnUsage:             nil,
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls: sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    1,
			events:   nil,
			caps: chat.Capabilities{
				Models: []chat.Model{
					{Name: "gpt-5.4", Thinking: []string{"low", "medium"}, ModelOnly: true},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "medium",
				}),
				Revision:        1,
				Images:          nil,
				SteerImages:     false,
				Commands:        nil,
				CommandsPending: false,
				Compact:         true,
				Steer:           true,
				Provisional:     false,
				ImageKnown:      true,
			},
		},
		toolPolicies: nil,
	}

	// Act by selecting an unsupported model and then selecting the active model with empty thinking.
	unsupportedErr := transport.Select(t.Context(), chat.Selection{
		Model:    "retired",
		Thinking: "high",
	}, nil)
	confirmErr := transport.Select(t.Context(), chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "",
	}, nil)

	// Assert unsupported fails with SelectionMismatchError and empty thinking confirms without RPC.
	var mismatch uc.SelectionMismatchError
	require.ErrorAs(t, unsupportedErr, &mismatch)
	require.NoError(t, confirmErr)
}

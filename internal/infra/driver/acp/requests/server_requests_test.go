//go:build !integration

package requests_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
)

// TestHandlePermissionAndUnknownMethods verifies permission selection, cancellation, and -32601 replies.
func TestHandlePermissionAndUnknownMethods(t *testing.T) {
	t.Parallel()

	// Arrange a permission request and an unknown server RPC request.
	permParams := `{"sessionId":"s1","toolCall":{"toolCallId":"t1","title":"bash"},` +
		`"options":[{"optionId":"opt-1","kind":"allow_once"}]}`
	permFrame := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("10"),
		Method:  framing.MethodRequestPermission,
		Params:  jsontext.Value(permParams),
		Result:  nil,
		Error:   nil,
	}
	unknownFrame := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value(`"srv-9"`),
		Method:  "fs/read_text_file",
		Params:  jsontext.Value(`{"path":"/etc/passwd"}`),
		Result:  nil,
		Error:   nil,
	}

	// Act by resolving permission to opt-1.
	ctx := t.Context()
	var selectedBuf bytes.Buffer
	diag, err := requests.Handle(
		ctx, ctx,
		&selectedBuf,
		permFrame,
		func(req requests.PermissionRequest) requests.PermissionDecision {
			require.Equal(t, "t1", req.ToolCall.ToolCallID)
			return requests.PermissionDecision{
				OptionID:   "opt-1",
				Diagnostic: "approved",
			}
		},
	)

	// Assert selected outcome and diagnostic are returned.
	require.NoError(t, err)
	require.Equal(t, "approved", diag)
	var selectedEnv framing.Envelope
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(selectedBuf.Bytes()), &selectedEnv))
	require.JSONEq(t, `{"outcome":{"outcome":"selected","optionId":"opt-1"}}`, string(selectedEnv.Result))

	// Act by passing a nil resolver (as during Interrupt cancel drain) to force cancellation.
	var cancelBuf bytes.Buffer
	_, err = requests.Handle(ctx, ctx, &cancelBuf, permFrame, nil)

	// Assert canceled outcome is written.
	require.NoError(t, err)
	var cancelEnv framing.Envelope
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(cancelBuf.Bytes()), &cancelEnv))
	expectedCancel := `{"outcome":{"outcome":"` + requests.OutcomeCancelled + `"}}`
	require.JSONEq(t, expectedCancel, string(cancelEnv.Result))

	// Act on unknown server request method (still returns -32601 even with nil resolver).
	var unknownBuf bytes.Buffer
	diag, err = requests.Handle(ctx, ctx, &unknownBuf, unknownFrame, nil)

	// Assert JSON-RPC -32601 error response is written so peers never stall.
	require.NoError(t, err)
	require.Empty(t, diag)
	var errEnv framing.Envelope
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(unknownBuf.Bytes()), &errEnv))
	var rpcErr framing.RPCError
	require.NoError(t, json.Unmarshal(errEnv.Error, &rpcErr))
	require.NotNil(t, rpcErr.Code)
	require.Equal(t, framing.MethodNotFoundCode, *rpcErr.Code)
}

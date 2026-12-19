//go:build !integration

package framing_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
)

// TestEnvelopeClassification verifies request, notification, and response discrimination.
func TestEnvelopeClassification(t *testing.T) {
	t.Parallel()

	// Arrange incoming envelopes for each JSON-RPC 2.0 message category.
	req := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  framing.MethodRequestPermission,
		Params:  jsontext.Value("{}"),
		Result:  nil,
		Error:   nil,
	}
	notif := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  framing.MethodSessionUpdate,
		Params:  jsontext.Value("{}"),
		Result:  nil,
		Error:   nil,
	}
	resp := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"ok":true}`),
		Error:   nil,
	}

	// Assert each envelope matches only its expected JSON-RPC message kind.
	require.True(t, req.IsRequest())
	require.False(t, req.IsNotification())
	require.False(t, req.IsResponse())

	require.True(t, notif.IsNotification())
	require.False(t, notif.IsRequest())
	require.False(t, notif.IsResponse())

	require.True(t, resp.IsResponse())
	require.False(t, resp.IsRequest())
	require.False(t, resp.IsNotification())
}

// TestEnvelopeResponse verifies valid result extraction and JSON-RPC error decoding.
func TestEnvelopeResponse(t *testing.T) {
	t.Parallel()

	// Arrange a valid response, a JSON-RPC error response, and an invalid non-object result.
	okEnv := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"sessionId":"s1"}`),
		Error:   nil,
	}
	errEnv := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   jsontext.Value(`{"code":-32601,"message":"not found","data":{"detail":"x"}}`),
	}
	badEnv := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("3"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`"string"`),
		Error:   nil,
	}

	// Act and Assert on each response envelope.
	val, err := okEnv.Response(framing.MethodSessionNew)
	require.NoError(t, err)
	require.JSONEq(t, `{"sessionId":"s1"}`, string(val))

	_, err = errEnv.Response(framing.MethodSessionResume)
	require.Error(t, err)
	require.Contains(t, err.Error(), "-32601")
	require.Contains(t, err.Error(), "not found")
	require.Contains(t, err.Error(), `"detail":"x"`)

	_, err = badEnv.Response(framing.MethodInitialize)
	require.Error(t, err)
}

// TestIDMatchesAndWriters verifies numeric/string ID matching and LF-delimited frame writers.
func TestIDMatchesAndWriters(t *testing.T) {
	t.Parallel()

	// Act and Assert numeric/string ID matching behavior.
	require.True(t, framing.IDMatches(jsontext.Value("42"), 42))
	require.True(t, framing.IDMatches(jsontext.Value(`"42"`), 42))
	require.False(t, framing.IDMatches(jsontext.Value("41"), 42))
	require.False(t, framing.IDMatches(nil, 42))

	// Arrange an output buffer for frame serialization.
	var buf bytes.Buffer

	// Act by writing a request, notification, result, and error frame.
	ctx := t.Context()
	require.NoError(
		t,
		framing.WriteRequest(ctx, &buf, 7, framing.MethodInitialize, map[string]int{"protocolVersion": 1}),
	)
	require.NoError(
		t,
		framing.WriteNotification(ctx, &buf, framing.MethodSessionCancel, map[string]string{"sessionId": "s"}),
	)
	require.NoError(t, framing.WriteResult(ctx, &buf, jsontext.Value("9"), map[string]string{"status": "ok"}))
	require.NoError(t, framing.WriteError(ctx, &buf, jsontext.Value(`"r1"`), framing.MethodNotFoundCode, "missing"))

	// Assert each line is valid JSON-RPC 2.0.
	lines := bytes.Split(bytes.TrimSuffix(buf.Bytes(), []byte("\n")), []byte("\n"))
	require.Len(t, lines, 4)
	for _, line := range lines {
		var env framing.Envelope
		require.NoError(t, json.Unmarshal(line, &env))
		require.Equal(t, framing.RPCVersion, env.Version)
	}
}

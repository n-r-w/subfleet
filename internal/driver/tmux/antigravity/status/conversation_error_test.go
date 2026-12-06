//go:build !integration

package status

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

// appendProtoBytes appends one length-delimited protobuf field.
func appendProtoBytes(dst []byte, field uint64, body []byte) []byte {
	dst = binary.AppendUvarint(dst, field<<3|wireBytes)
	dst = binary.AppendUvarint(dst, uint64(len(body)))
	return append(dst, body...)
}

// appendProtoVarint appends one varint protobuf field.
func appendProtoVarint(dst []byte, field, value uint64) []byte {
	dst = binary.AppendUvarint(dst, field<<3|wireVarint)
	return binary.AppendUvarint(dst, value)
}

// buildErrorStepPayload constructs a synthetic Antigravity step_type=17 protobuf payload.
func buildErrorStepPayload(terminal bool, userErr, shortErr, modelErr string) []byte {
	var body []byte
	if userErr != "" {
		body = appendProtoBytes(body, errorUserMessageField, []byte(userErr))
	}
	if shortErr != "" {
		body = appendProtoBytes(body, errorShortField, []byte(shortErr))
	}
	if modelErr != "" {
		body = appendProtoBytes(body, errorModelMessageField, []byte(modelErr))
	}
	var errMsg []byte
	errMsg = appendProtoBytes(errMsg, errorBodyField, body)
	if terminal {
		errMsg = appendProtoVarint(errMsg, terminalErrorFlagField, 1)
	}
	return appendProtoBytes(nil, stepErrorMessageField, errMsg)
}

// buildRichErrorStepPayload constructs a synthetic step_type=17 payload covering all CortexErrorDetails fields.
func buildRichErrorStepPayload(
	terminal bool,
	userErr, shortErr, fullErr, details, modelErr, rpcDetails string,
	parts []struct{ text, url string },
) []byte {
	var body []byte
	if userErr != "" {
		body = appendProtoBytes(body, errorUserMessageField, []byte(userErr))
	}
	if shortErr != "" {
		body = appendProtoBytes(body, errorShortField, []byte(shortErr))
	}
	if fullErr != "" {
		body = appendProtoBytes(body, errorFullField, []byte(fullErr))
	}
	if details != "" {
		body = appendProtoBytes(body, errorDetailsField, []byte(details))
	}
	for _, part := range parts {
		var nested []byte
		if part.text != "" {
			nested = appendProtoBytes(nested, structuredPartTextField, []byte(part.text))
		}
		if part.url != "" {
			nested = appendProtoBytes(nested, structuredPartURLField, []byte(part.url))
		}
		body = appendProtoBytes(body, errorStructuredPartsField, nested)
	}
	if modelErr != "" {
		body = appendProtoBytes(body, errorModelMessageField, []byte(modelErr))
	}
	if rpcDetails != "" {
		body = appendProtoBytes(body, errorRPCDetailsField, []byte(rpcDetails))
	}
	var errMsg []byte
	errMsg = appendProtoBytes(errMsg, errorBodyField, body)
	if terminal {
		errMsg = appendProtoVarint(errMsg, terminalErrorFlagField, 1)
	}
	return appendProtoBytes(nil, stepErrorMessageField, errMsg)
}

// TestDecodeRichCortexErrorDetails verifies full CortexErrorDetails fields, precedence, and validation URL extraction.
func TestDecodeRichCortexErrorDetails(t *testing.T) {
	t.Parallel()

	// Arrange payloads covering full_error priority, structured_error_parts, details, and rpc_error_details.
	const verifyURL = "https://accounts.google.com/verify?token=abc&continue=1"
	payloadStructured := buildRichErrorStepPayload(
		true,
		"user fallback",
		"short summary",
		"full error detail",
		`{"reason":"VALIDATION_REQUIRED"}`,
		"model error",
		"",
		[]struct{ text, url string }{
			{text: "Verify your account to continue.", url: verifyURL},
		},
	)
	payloadJSONDetails := buildRichErrorStepPayload(
		true,
		"Account verification required.",
		"",
		"",
		`{"reason":"VALIDATION_REQUIRED","validation_url":"https://accounts.google.com/verify?token=abc\u0026continue=1"}`,
		"",
		`{"error":{"status":"PERMISSION_DENIED"}}`,
		nil,
	)
	payloadEscapedRPC := buildRichErrorStepPayload(
		false,
		"",
		"INVALID_THINKING_SIGNATURE",
		"",
		"",
		"",
		`{"message":"nested \"validation_url\":\"https://accounts.google.com/verify?step=2\""}`,
		nil,
	)

	// Act by decoding each payload.
	gotStructured, ok1 := decodeErrorStep(payloadStructured, true)
	gotJSON, ok2 := decodeErrorStep(payloadJSONDetails, true)
	gotRPC, ok3 := decodeErrorStep(payloadEscapedRPC, false)

	// Assert full_error priority, structured text/url extraction, JSON unicode unescaping, and non-terminal enrichment.
	require.True(t, ok1)
	require.Contains(t, gotStructured.Message, "full error detail")
	require.Contains(t, gotStructured.Message, "Verify your account to continue.")
	require.Equal(t, verifyURL, gotStructured.ValidationURL)
	require.JSONEq(t, `{"reason":"VALIDATION_REQUIRED"}`, gotStructured.Details)

	require.True(t, ok2)
	require.Equal(t, "Account verification required.", gotJSON.Message)
	require.Equal(t, verifyURL, gotJSON.ValidationURL)
	require.JSONEq(t, `{"error":{"status":"PERMISSION_DENIED"}}`, gotJSON.RPCErrorDetails)

	require.True(t, ok3)
	require.Equal(t, "INVALID_THINKING_SIGNATURE", gotRPC.Message)
	require.Equal(t, "https://accounts.google.com/verify?step=2", gotRPC.ValidationURL)
}

// TestExtractValidationURL verifies URL extraction across JSON keys, escaped JSON, and VALIDATION_REQUIRED text.
func TestExtractValidationURL(t *testing.T) {
	t.Parallel()

	// Arrange representative log and error payloads.
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			name: "plain JSON validation_url with unicode escape",
			text: `{"error":"VALIDATION_REQUIRED","validation_url":"https://example.com/v?a=1\u0026b=2"}`,
			want: "https://example.com/v?a=1&b=2",
		},
		{
			name: "escaped JSON validation_url in log line",
			text: `level=error msg="rpc failed: {\"validation_url\":\"https://example.com/escaped?x=1\"}"`,
			want: "https://example.com/escaped?x=1",
		},
		{
			name: "plain text URL alongside VALIDATION_REQUIRED",
			text: "VALIDATION_REQUIRED: open https://example.com/verify-now. to continue",
			want: "https://example.com/verify-now",
		},
		{
			name: "unrelated URL without validation context is ignored",
			text: "see https://example.com/docs for help",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act and Assert extracted verification URL matches expected value.
			require.Equal(t, tc.want, ExtractValidationURL(tc.text))
		})
	}
}

// TestDecodeTerminalError distinguishes terminal conversation errors from retryable and malformed payloads.
func TestDecodeTerminalError(t *testing.T) {
	t.Parallel()

	// Arrange terminal, fallback-field, retryable, and malformed payloads.
	cases := []struct {
		name    string
		payload []byte
		wantMsg string
		wantOK  bool
	}{
		{
			name: "terminal error prefers full message",
			payload: buildErrorStepPayload(
				true,
				"Agent execution terminated due to error.",
				"RESOURCE_EXHAUSTED (code 429): Individual quota reached.",
				"user fallback",
			),
			wantMsg: "RESOURCE_EXHAUSTED (code 429): Individual quota reached.",
			wantOK:  true,
		},
		{
			name: "terminal error falls back to user then short message",
			payload: buildErrorStepPayload(
				true,
				"Short error",
				"",
				"User error detail",
			),
			wantMsg: "User error detail",
			wantOK:  true,
		},
		{
			name: "terminal error falls back to short message",
			payload: buildErrorStepPayload(
				true,
				"Agent execution terminated due to error.",
				"",
				"",
			),
			wantMsg: "Agent execution terminated due to error.",
			wantOK:  true,
		},
		{
			name: "retryable error without terminal flag is ignored",
			payload: buildErrorStepPayload(
				false,
				"",
				"API error (attempt 1): transport error (Unavailable, HTTP 503)",
				"",
			),
			wantMsg: "",
			wantOK:  false,
		},
		{
			name:    "truncated payload is rejected safely",
			payload: []byte{0xc2, 0x01, 0x7f, 0x01},
			wantMsg: "",
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by decoding the protobuf error payload.
			got, ok := decodeErrorStep(tc.payload, true)

			// Assert the decoded error text and terminal classification.
			require.Equal(t, tc.wantOK, ok)
			require.Equal(t, tc.wantMsg, got.Message)
		})
	}
}

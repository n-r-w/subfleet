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
func buildErrorStepPayload(terminal bool, shortErr, fullErr, userErr string) []byte {
	var body []byte
	if shortErr != "" {
		body = appendProtoBytes(body, errorShortField, []byte(shortErr))
	}
	if fullErr != "" {
		body = appendProtoBytes(body, errorFullField, []byte(fullErr))
	}
	if userErr != "" {
		body = appendProtoBytes(body, errorUserField, []byte(userErr))
	}
	var errMsg []byte
	errMsg = appendProtoBytes(errMsg, errorBodyField, body)
	if terminal {
		errMsg = appendProtoVarint(errMsg, terminalErrorFlagField, 1)
	}
	return appendProtoBytes(nil, stepErrorMessageField, errMsg)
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
			got, ok := decodeTerminalError(tc.payload)

			// Assert the decoded error text and terminal classification.
			require.Equal(t, tc.wantOK, ok)
			require.Equal(t, tc.wantMsg, got)
		})
	}
}

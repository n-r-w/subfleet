//go:build !integration

package hook

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestExtractOrchestratorToken verifies recursive token extraction across JSON shapes and depth bounds.
func TestExtractOrchestratorToken(t *testing.T) {
	t.Parallel()

	// Arrange candidate JSON payloads covering direct objects, arrays, nested strings, and edge cases.
	tests := []struct {
		name   string
		values []jsontext.Value
		want   string
	}{
		{
			name:   "direct object field",
			values: []jsontext.Value{jsontext.Value(`{"orchestrator_token":"sfo_direct"}`)},
			want:   "sfo_direct",
		},
		{
			name:   "trimmed whitespace",
			values: []jsontext.Value{jsontext.Value(`{"orchestrator_token":"  sfo_trimmed  "}`)},
			want:   "sfo_trimmed",
		},
		{
			name: "mcp call tool result text array",
			values: []jsontext.Value{
				jsontext.Value(
					`{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_mcp_result\",\"extra\":1}"}]}`,
				),
			},
			want: "sfo_mcp_result",
		},
		{
			name: "selects first non-empty candidate",
			values: []jsontext.Value{
				jsontext.Value(`{"other":"value"}`),
				jsontext.Value(`{"orchestrator_token":"   "}`),
				jsontext.Value(`{"nested":{"orchestrator_token":"sfo_second"}}`),
				jsontext.Value(`{"orchestrator_token":"sfo_third"}`),
			},
			want: "sfo_second",
		},
		{
			name:   "plain string without embedded json",
			values: []jsontext.Value{jsontext.Value(`"not json at all"`)},
			want:   "",
		},
		{
			name:   "null and malformed json",
			values: []jsontext.Value{nil, jsontext.Value(`null`), jsontext.Value(`{invalid`), jsontext.Value(`123`)},
			want:   "",
		},
		{
			name: "exceeds max depth bound",
			values: []jsontext.Value{
				jsontext.Value(`{"a":{"b":{"c":{"d":{"e":{"f":{"orchestrator_token":"sfo_too_deep"}}}}}}}`),
			},
			want: "",
		},
		{
			name: "within max depth bound",
			values: []jsontext.Value{
				jsontext.Value(`{"a":{"b":{"c":{"d":{"e":{"orchestrator_token":"sfo_at_limit"}}}}}}`),
			},
			want: "sfo_at_limit",
		},
	}

	// Act & Assert each payload resolves to the expected token.
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ExtractOrchestratorToken(tc.values...))
		})
	}

	// Assert MaxHookPayload constant is set to 4 MiB.
	require.Equal(t, 4<<20, MaxHookPayload)
}

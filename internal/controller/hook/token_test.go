//go:build !integration

package hook

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestExtractOrchestratorToken verifies recursive token extraction across JSON shapes and depth bounds.
func TestExtractOrchestratorToken(t *testing.T) {
	t.Parallel()

	// Arrange candidate JSON payloads covering direct objects, arrays, nested strings, and edge cases.
	tests := []struct {
		name   string
		values [][]byte
		want   string
	}{
		{
			name:   "direct object field",
			values: [][]byte{[]byte(`{"orchestrator_token":"sfo_direct"}`)},
			want:   "sfo_direct",
		},
		{
			name:   "trimmed whitespace",
			values: [][]byte{[]byte(`{"orchestrator_token":"  sfo_trimmed  "}`)},
			want:   "sfo_trimmed",
		},
		{
			name: "mcp call tool result text array",
			values: [][]byte{
				[]byte(
					`{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_mcp_result\",\"extra\":1}"}]}`,
				),
			},
			want: "sfo_mcp_result",
		},
		{
			name: "selects first non-empty candidate",
			values: [][]byte{
				[]byte(`{"other":"value"}`),
				[]byte(`{"orchestrator_token":"   "}`),
				[]byte(`{"nested":{"orchestrator_token":"sfo_second"}}`),
				[]byte(`{"orchestrator_token":"sfo_third"}`),
			},
			want: "sfo_second",
		},
		{
			name:   "plain string without embedded json",
			values: [][]byte{[]byte(`"not json at all"`)},
			want:   "",
		},
		{
			name:   "null and malformed json",
			values: [][]byte{nil, []byte(`null`), []byte(`{invalid`), []byte(`123`)},
			want:   "",
		},
		{
			name: "exceeds max depth bound",
			values: [][]byte{
				[]byte(`{"a":{"b":{"c":{"d":{"e":{"f":{"orchestrator_token":"sfo_too_deep"}}}}}}}`),
			},
			want: "",
		},
		{
			name: "within max depth bound",
			values: [][]byte{
				[]byte(`{"a":{"b":{"c":{"d":{"e":{"orchestrator_token":"sfo_at_limit"}}}}}}`),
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
}

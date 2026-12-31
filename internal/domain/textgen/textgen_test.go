//go:build !integration

package textgen

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCommandErrorFormattingAndUnwrap verifies Error formatting across Cause/Stderr combinations and Unwrap.
func TestCommandErrorFormattingAndUnwrap(t *testing.T) {
	t.Parallel()

	// Arrange representative CommandError cases covering cause-only, stderr-only, and combined failures.
	sentinel := errors.New("exit status 7")
	cases := []struct {
		name      string
		err       *CommandError
		wantText  string
		wantCause error
	}{
		{
			name: "cause and stderr",
			err: &CommandError{
				Cause:      sentinel,
				Diagnostic: "",
				Stderr:     "model not found",
			},
			wantText:  "exit status 7: model not found",
			wantCause: sentinel,
		},
		{
			name: "cause only",
			err: &CommandError{
				Cause:      sentinel,
				Diagnostic: "",
				Stderr:     "",
			},
			wantText:  "exit status 7",
			wantCause: sentinel,
		},
		{
			name: "stderr only",
			err: &CommandError{
				Cause:      nil,
				Diagnostic: "",
				Stderr:     "bare diagnostic",
			},
			wantText:  "bare diagnostic",
			wantCause: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by formatting and unwrapping the error.
			gotText := tc.err.Error()
			gotCause := tc.err.Unwrap()

			// Assert the formatted string and wrapped sentinel match expectations.
			assert.Equal(t, tc.wantText, gotText)
			if tc.wantCause != nil {
				require.ErrorIs(t, tc.err, tc.wantCause)
			} else {
				assert.NoError(t, gotCause)
			}
		})
	}
}

// TestCleanOutput strips CRLF, leading reasoning blocks, and outer Markdown fences while preserving inner content.
func TestCleanOutput(t *testing.T) {
	t.Parallel()

	// Arrange outputs covering CRLF, think blocks, unicode think blocks, fences, and unclosed tags.
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "think and outer fence with CRLF",
			input: " \r\n<think>\r\nplan\r\n</think>\r\n```markdown\r\nHello world\r\n\r\nBody\r\n```\r\n ",
			want:  "Hello world\n\nBody",
		},
		{
			name:  "unicode think block inside fence",
			input: "```text\n◁think▷internal notes◁/think▷\nFinal title\n```",
			want:  "Final title",
		},
		{
			name:  "unclosed think tag preserved",
			input: "<think>still thinking without close",
			want:  "<think>still thinking without close",
		},
		{
			name:  "embedded fence without outer wrapper preserved",
			input: "Summary\n\n```go\nfmt.Println()\n```",
			want:  "Summary\n\n```go\nfmt.Println()\n```",
		},
		{
			name:  "opening fence without closing fence preserved",
			input: "```text\nunclosed body",
			want:  "```text\nunclosed body",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by cleaning the model output.
			got := CleanOutput(tc.input)

			// Assert only outer wrappers and leading reasoning blocks were removed.
			assert.Equal(t, tc.want, got)
		})
	}
}

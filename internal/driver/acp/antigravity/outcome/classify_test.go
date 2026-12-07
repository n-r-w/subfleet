//go:build !integration

package outcome

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/acp/submission"
)

// TestFilterBlockAndRetryNotice verifies retry notices are suppressed without failing completed turns.
func TestFilterBlockAndRetryNotice(t *testing.T) {
	t.Parallel()

	// Arrange a standalone retry notice and a mixed block containing a retry notice plus answer text.
	filtered, keep := FilterBlock(state.Text, "⚠ Model produced invalid output.")
	require.False(t, keep)
	require.Empty(t, filtered)

	filtered, keep = FilterBlock(state.Text, "⚠ Model produced invalid output.\nFinal answer.")
	require.True(t, keep)
	require.Equal(t, "Final answer.", filtered)

	// Assert thinking blocks are never filtered.
	filtered, keep = FilterBlock(state.Thinking, "⚠ Model produced invalid output.")
	require.True(t, keep)
	require.Equal(t, "⚠ Model produced invalid output.", filtered)

	// Arrange indented Markdown code blocks with and without a retry notice line.
	indented := "    func main() {\n        println(\"hi\")\n    }\n"
	keptPlain, okPlain := FilterBlock(state.Text, indented)
	require.True(t, okPlain)
	require.Equal(t, indented, keptPlain)

	withRetry := "⚠ Model produced invalid output.\n" + indented
	keptRetry, okRetry := FilterBlock(state.Text, withRetry)
	require.True(t, okRetry)
	require.Equal(t, indented, keptRetry)

	// Act by classifying a normal end_turn whose retained text has leading indentation.
	resIndented := Classify(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  keptRetry,
		RawAssistantText: withRetry,
	}, "", 0)
	require.NoError(t, resIndented.Failure)
	require.Equal(t, indented, resIndented.Response)

	// Act by classifying a normal end_turn whose raw text included a retry notice.
	res := Classify(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "Final answer.",
		RawAssistantText: "⚠ Model produced invalid output.\nFinal answer.",
	}, "", 0)

	// Assert the turn settles as completed with the filtered response and no failure.
	require.NoError(t, res.Failure)
	require.False(t, res.Stopped)
	require.False(t, res.NonResumable)
	require.Empty(t, res.Diagnostics)
	require.Equal(t, "Final answer.", res.Response)
}

// TestClassifyUpstreamFailurePrefixes verifies every Antigravity upstream failure notice settles as failed.
func TestClassifyUpstreamFailurePrefixes(t *testing.T) {
	t.Parallel()

	// Arrange every documented Antigravity upstream failure prefix.
	notices := []string{
		"⚠ Individual quota reached for this model.",
		"⚠ Third-party quota reached.",
		"⚠ You have exhausted your quota on this model.",
		"⚠ Verification Required",
		"⚠ agent executor error: upstream timeout",
		"⚠ failed to construct executor: plan model not specified",
		"⚠ request failed (code 503): service unavailable",
		"⚠ There was a network issue connecting to the server, please try again.",
		"⚠ RESOURCE_EXHAUSTED (code 429): too many requests",
		"⚠ INTERNAL (code 500): backend failure",
	}

	// Act and assert each notice is filtered from text progress and classified as a failure with diagnostic.
	for _, notice := range notices {
		t.Run(notice, func(t *testing.T) {
			t.Parallel()
			filtered, keep := FilterBlock(state.Text, notice)
			require.False(t, keep)
			require.Empty(t, filtered)

			res := Classify(submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: notice,
			}, "", 0)
			require.Error(t, res.Failure)
			require.Contains(t, res.Failure.Error(), notice)
			require.Empty(t, res.Response)
			require.False(t, res.Stopped)
			require.Len(t, res.Diagnostics, 1)
			require.Contains(t, res.Diagnostics[0], notice)
		})
	}
}

// TestClassifyPoisonedSessions verifies every poisoned-session signature marks NonResumable true.
func TestClassifyPoisonedSessions(t *testing.T) {
	t.Parallel()

	// Arrange poisoned-session failures across notices and RPC errors.
	cases := []struct {
		name  string
		input submission.TurnInput
	}{
		{
			name: "INVALID_THINKING_SIGNATURE",
			input: submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: "⚠ INVALID_ARGUMENT (code 400): INVALID_THINKING_SIGNATURE",
			},
		},
		{
			name: "Corrupted thought signature case-insensitive",
			input: submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: "⚠ agent executor error: corrupted THOUGHT signature detected",
			},
		},
		{
			name: "MODEL_PLACEHOLDER_",
			input: submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: "⚠ agent executor error: unsupported MODEL_PLACEHOLDER_M26",
			},
		},
		{
			name: "Failed to rebuild agent",
			input: submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: "⚠ agent executor error: Failed to rebuild agent for trajectory",
			},
		},
		{
			name: "standalone warning Failed to rebuild agent",
			input: submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: "⚠ Failed to rebuild agent: trajectory corrupted",
			},
		},
		{
			name: "standalone warning INVALID_THINKING_SIGNATURE",
			input: submission.TurnInput{
				StopReason:       submission.StopReasonEndTurn,
				RPCError:         nil,
				AccumulatedText:  "",
				RawAssistantText: "⚠ INVALID_THINKING_SIGNATURE",
			},
		},
		{
			name: "post-rebuild Session not found",
			input: submission.TurnInput{
				StopReason:       "",
				RPCError:         errors.New("Session not found after rebuild failure"),
				AccumulatedText:  "",
				RawAssistantText: "",
			},
		},
	}

	// Act and assert each poisoned case settles as failed with NonResumable true and a diagnostic.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := Classify(tc.input, "", 0)
			require.Error(t, res.Failure)
			require.True(t, res.NonResumable)
			require.Empty(t, res.Response)
			require.Len(t, res.Diagnostics, 1)
			require.Contains(t, res.Diagnostics[0], "poisoned")
		})
	}

	// Negative control: ordinary non-warning assistant prose discussing poison terms settles as completed.
	prose := "The error INVALID_THINKING_SIGNATURE or Failed to rebuild agent means the session is poisoned."
	kept, ok := FilterBlock(state.Text, prose)
	require.True(t, ok)
	require.Equal(t, prose, kept)
	normalRes := Classify(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  prose,
		RawAssistantText: prose,
	}, "", 0)
	require.NoError(t, normalRes.Failure)
	require.False(t, normalRes.NonResumable)
	require.Equal(t, prose, normalRes.Response)
}

// TestExtractValidationURL verifies JSON-escaped, double-escaped, and fallback VALIDATION_REQUIRED URL extraction.
func TestExtractValidationURL(t *testing.T) {
	t.Parallel()

	// Arrange three encoding formats emitted by Antigravity logs.
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "json escaped",
			raw:  `{"error":{"validation_url":"https:\/\/accounts.google.com\/verify?a=1\u0026b=2"}}`,
			want: "https://accounts.google.com/verify?a=1&b=2",
		},
		{
			name: "double escaped",
			raw:  `details: \"validation_url\":\"https://accounts.google.com/challenge?id=99\"`,
			want: "https://accounts.google.com/challenge?id=99",
		},
		{
			name: "fallback http url on VALIDATION_REQUIRED line",
			raw:  `2026-12-07 ERROR VALIDATION_REQUIRED please open https://accounts.google.com/v/abc123).`,
			want: "https://accounts.google.com/v/abc123",
		},
	}

	// Act and assert each format extracts the clean URL.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, extractValidationURL(tc.raw))
		})
	}
}

// TestFencedCodeBlocksPreserveWarningExamples verifies fenced warning lines are neither stripped nor misclassified.
func TestFencedCodeBlocksPreserveWarningExamples(t *testing.T) {
	t.Parallel()

	// Arrange a standalone warning vs the same warning inside a fenced code block split across two flushes.
	standalone := "⚠ Failed to rebuild agent: trajectory corrupted"
	standaloneRes := Classify(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  "",
		RawAssistantText: standalone,
	}, "", 0)
	require.Error(t, standaloneRes.Failure)
	require.True(t, standaloneRes.NonResumable)

	// Act: stream a fenced code block split across two FilterBlock flushes within one turn.
	turnFilter := NewBlockFilter()
	part1, keep1 := turnFilter(state.Text, "Example:\n```text")
	part2, keep2 := turnFilter(state.Text, standalone+"\n```")

	// Assert both parts are preserved verbatim and the completed turn settles without failure.
	require.True(t, keep1)
	require.True(t, keep2)
	require.Equal(t, "Example:\n```text", part1)
	require.Equal(t, standalone+"\n```", part2)

	combined := part1 + "\n" + part2
	fencedRes := Classify(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  combined,
		RawAssistantText: combined,
	}, "", 0)
	require.NoError(t, fencedRes.Failure)
	require.False(t, fencedRes.NonResumable)
	require.Equal(t, combined, fencedRes.Response)

	// Assert tilde fences also protect warning examples and a fresh turn filter does not inherit open fences.
	tildeBlock := "~~~\n⚠ Individual quota reached\n~~~"
	keptTilde, okTilde := FilterBlock(state.Text, tildeBlock)
	require.True(t, okTilde)
	require.Equal(t, tildeBlock, keptTilde)
	tildeRes := Classify(submission.TurnInput{
		StopReason:       submission.StopReasonEndTurn,
		RPCError:         nil,
		AccumulatedText:  tildeBlock,
		RawAssistantText: tildeBlock,
	}, "", 0)
	require.NoError(t, tildeRes.Failure)
}

// TestRPCErrorIgnoresExplanatoryAssistantProse verifies prose terms do not trigger poison or verification enrichment.
func TestRPCErrorIgnoresExplanatoryAssistantProse(t *testing.T) {
	t.Parallel()

	// Arrange an RPC timeout after assistant prose mentioning INVALID_THINKING_SIGNATURE and verification required.
	prose := "If you see INVALID_THINKING_SIGNATURE or verification required, start a fresh session."
	res := Classify(submission.TurnInput{
		StopReason:       "",
		RPCError:         errors.New("request timed out"),
		AccumulatedText:  prose,
		RawAssistantText: prose,
	}, "", 0)

	// Assert the timeout fails without NonResumable or verification URL enrichment.
	require.Error(t, res.Failure)
	require.Equal(t, "request timed out", res.Failure.Error())
	require.False(t, res.NonResumable)
}

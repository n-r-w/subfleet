//go:build !integration

package antigravity

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
)

// filterBlock applies a fresh turn-scoped block filter to a single text block.
func filterBlock(kind execution.OutputKind, text string) (string, bool) {
	return (&launchSession{}).NewBlockFilter()(kind, text)
}

// TestFilterBlockAndRetryNotice verifies retry notices are suppressed without failing completed turns.
func TestFilterBlockAndRetryNotice(t *testing.T) {
	t.Parallel()

	// Arrange a standalone retry notice and a mixed block containing a retry notice plus answer text.
	filtered, keep := filterBlock(execution.Text, "⚠ Model produced invalid output.")
	require.False(t, keep)
	require.Empty(t, filtered)

	filtered, keep = filterBlock(execution.Text, "⚠ Model produced invalid output.\nFinal answer.")
	require.True(t, keep)
	require.Equal(t, "Final answer.", filtered)

	// Assert thinking blocks are never filtered.
	filtered, keep = filterBlock(execution.Thinking, "⚠ Model produced invalid output.")
	require.True(t, keep)
	require.Equal(t, "⚠ Model produced invalid output.", filtered)

	// Arrange indented Markdown code blocks with and without a retry notice line.
	indented := "    func main() {\n        println(\"hi\")\n    }\n"
	keptPlain, okPlain := filterBlock(execution.Text, indented)
	require.True(t, okPlain)
	require.Equal(t, indented, keptPlain)

	withRetry := "⚠ Model produced invalid output.\n" + indented
	keptRetry, okRetry := filterBlock(execution.Text, withRetry)
	require.True(t, okRetry)
	require.Equal(t, indented, keptRetry)

	// Act by classifying a normal end_turn whose retained text has leading indentation.
	resIndented := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: keptRetry,
		OpenText:        "",
	}, withRetry, keptRetry, "", 0).outcome
	require.NoError(t, resIndented.Failure)
	require.Equal(t, indented, resIndented.Response)

	// Act by classifying a normal end_turn whose raw text included a retry notice.
	res := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: "Final answer.",
		OpenText:        "",
	}, "⚠ Model produced invalid output.\nFinal answer.", "Final answer.", "", 0).outcome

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
			filtered, keep := filterBlock(execution.Text, notice)
			require.False(t, keep)
			require.Empty(t, filtered)

			classified := classifyTurn(submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: "",
				OpenText:        "",
			}, notice, "", "", 0)
			res := classified.outcome
			require.Error(t, res.Failure)
			require.Contains(t, res.Failure.Error(), notice)
			require.Empty(t, res.Response)
			require.False(t, res.Stopped)
			require.Len(t, res.Diagnostics, 1)
			require.Contains(t, res.Diagnostics[0], notice)
			require.Equal(t, notice == verificationRequiredNotice, classified.transientVerification)
		})
	}
}

// TestClassifyCompaction checks that only compaction treats retained text on end_turn as a refusal.
func TestClassifyCompaction(t *testing.T) {
	t.Parallel()
	const rejection = "Conversation is too short to compact."
	const quota = "⚠ Individual quota reached for this model."
	const poison = "⚠ agent executor error: INVALID_THINKING_SIGNATURE"
	for _, tc := range []struct {
		name, text, failure string
		poisoned            bool
	}{
		{name: "empty success", text: "", failure: "", poisoned: false},
		{name: "text refusal", text: "  " + rejection + "  ", failure: rejection, poisoned: false},
		{name: "filtered quota", text: quota, failure: quota, poisoned: false},
		{name: "poisoned session", text: poison, failure: poison, poisoned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a completed exchange after applying the session's text filter.
			session := &launchSession{}
			kept, _ := session.NewBlockFilter()(execution.Text, tc.text)
			in := submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: kept,
				OpenText:        "",
			}

			// Act through the compaction-specific classifier.
			out := session.ClassifyCompaction(in)

			// Assert resumability and diagnostics, including messages hidden from ordinary output.
			if tc.failure == "" {
				require.NoError(t, out.Failure)
			} else {
				require.ErrorContains(t, out.Failure, tc.failure)
			}
			require.Equal(t, tc.poisoned, out.NonResumable)
			if tc.text == quota || tc.text == poison {
				require.Empty(t, kept)
			}
			if tc.text != "" && tc.failure == rejection {
				// Act and assert that the same retained text stays valid in an ordinary turn.
				ordinary := session.ClassifyTurn(in)
				require.NoError(t, ordinary.Failure)
				require.Equal(t, kept, ordinary.Response)
			}
		})
	}
}

// TestClassifyPoisonedSessions verifies every poisoned-session signature marks NonResumable true.
func TestClassifyPoisonedSessions(t *testing.T) {
	t.Parallel()

	// Arrange poisoned-session failures across notices and RPC errors.
	cases := []struct {
		name    string
		input   submission.TurnInput
		rawText string
	}{
		{
			name: "INVALID_THINKING_SIGNATURE",
			input: submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: "",
				OpenText:        "",
			},
			rawText: "⚠ INVALID_ARGUMENT (code 400): INVALID_THINKING_SIGNATURE",
		},
		{
			name: "Corrupted thought signature case-insensitive",
			input: submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: "",
				OpenText:        "",
			},
			rawText: "⚠ agent executor error: corrupted THOUGHT signature detected",
		},
		{
			name: "Failed to rebuild agent",
			input: submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: "",
				OpenText:        "",
			},
			rawText: "⚠ agent executor error: Failed to rebuild agent for trajectory",
		},
		{
			name: "standalone warning Failed to rebuild agent",
			input: submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: "",
				OpenText:        "",
			},
			rawText: "⚠ Failed to rebuild agent: trajectory corrupted",
		},
		{
			name: "standalone warning INVALID_THINKING_SIGNATURE",
			input: submission.TurnInput{
				StopReason:      submission.StopReasonEndTurn,
				RPCError:        nil,
				AccumulatedText: "",
				OpenText:        "",
			},
			rawText: "⚠ INVALID_THINKING_SIGNATURE",
		},
		{
			name: "post-rebuild Session not found",
			input: submission.TurnInput{
				StopReason:      "",
				RPCError:        errors.New("Session not found after rebuild failure"),
				AccumulatedText: "",
				OpenText:        "",
			},
			rawText: "",
		},
	}

	// Act and assert each poisoned case settles as failed with NonResumable true and a diagnostic.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			classified := classifyTurn(tc.input, tc.rawText, tc.input.AccumulatedText, "", 0)
			res := classified.outcome
			require.Error(t, res.Failure)
			require.True(t, res.NonResumable)
			require.False(t, classified.transientVerification)
			require.Empty(t, res.Response)
			require.Len(t, res.Diagnostics, 1)
			require.Contains(t, res.Diagnostics[0], "poisoned")
		})
	}

	// Negative control: ordinary non-warning assistant prose discussing poison terms settles as completed.
	prose := "The error INVALID_THINKING_SIGNATURE or Failed to rebuild agent means the session is poisoned."
	kept, ok := filterBlock(execution.Text, prose)
	require.True(t, ok)
	require.Equal(t, prose, kept)
	normalRes := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: prose,
		OpenText:        "",
	}, prose, prose, "", 0).outcome
	require.NoError(t, normalRes.Failure)
	require.False(t, normalRes.NonResumable)
	require.Equal(t, prose, normalRes.Response)
}

// TestPlaceholderModelErrorIsResumable verifies unresolved MODEL_PLACEHOLDER_* executor errors
// fail the turn without marking the session permanently poisoned.
func TestPlaceholderModelErrorIsResumable(t *testing.T) {
	t.Parallel()

	// Arrange an executor failure caused by an unresolved placeholder model key.
	const rawText = "⚠ failed to construct executor: unknown model key MODEL_PLACEHOLDER_M532: model not found"

	// Act by classifying the turn outcome.
	classified := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: "",
		OpenText:        "",
	}, rawText, "", "", 0)

	// Assert the turn fails cleanly without poisoning the session.
	require.Error(t, classified.outcome.Failure)
	require.False(t, classified.outcome.NonResumable)
	require.False(t, classified.transientVerification)
	require.NotContains(t, classified.outcome.Failure.Error(), "poisoned")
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
	standaloneRes := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: "",
		OpenText:        "",
	}, standalone, "", "", 0).outcome
	require.Error(t, standaloneRes.Failure)
	require.True(t, standaloneRes.NonResumable)

	// Act: stream a fenced code block split across two filterBlock flushes within one turn.
	turnFilter := (&launchSession{}).NewBlockFilter()
	part1, keep1 := turnFilter(execution.Text, "Example:\n```text")
	part2, keep2 := turnFilter(execution.Text, standalone+"\n```")

	// Assert both parts are preserved verbatim and the completed turn settles without failure.
	require.True(t, keep1)
	require.True(t, keep2)
	require.Equal(t, "Example:\n```text", part1)
	require.Equal(t, standalone+"\n```", part2)

	combined := part1 + "\n" + part2
	fencedRes := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: combined,
		OpenText:        "",
	}, combined, combined, "", 0).outcome
	require.NoError(t, fencedRes.Failure)
	require.False(t, fencedRes.NonResumable)
	require.Equal(t, combined, fencedRes.Response)

	// Assert tilde fences also protect warning examples and a fresh turn filter does not inherit open fences.
	tildeBlock := "~~~\n⚠ Individual quota reached\n~~~"
	keptTilde, okTilde := filterBlock(execution.Text, tildeBlock)
	require.True(t, okTilde)
	require.Equal(t, tildeBlock, keptTilde)
	tildeRes := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: tildeBlock,
		OpenText:        "",
	}, tildeBlock, tildeBlock, "", 0).outcome
	require.NoError(t, tildeRes.Failure)
}

// TestImageRefusalPreservesPeerDiagnostic verifies image rejection text survives profile classification unchanged.
func TestImageRefusalPreservesPeerDiagnostic(t *testing.T) {
	t.Parallel()

	// Arrange a native refusal with a multiline peer diagnostic.
	const diagnostic = "request ACP session/prompt: JSON-RPC error -32602: Image rejected\n" +
		"Unsupported media type: image/webp\n"
	input := submission.TurnInput{
		StopReason:      "",
		RPCError:        errors.New(diagnostic),
		AccumulatedText: "",
		OpenText:        "",
	}

	// Act by classifying the failed turn.
	result := classifyTurn(input, "", "", "", 0)

	// Assert the original response is preserved in both diagnostic surfaces.
	require.EqualError(t, result.outcome.Failure, diagnostic)
	require.Equal(t, []string{diagnostic}, result.outcome.Diagnostics)
}

// TestRPCErrorIgnoresExplanatoryAssistantProse verifies prose terms do not trigger poison or verification enrichment.
func TestRPCErrorIgnoresExplanatoryAssistantProse(t *testing.T) {
	t.Parallel()

	// Arrange an RPC timeout after assistant prose mentioning INVALID_THINKING_SIGNATURE and verification required.
	prose := "If you see INVALID_THINKING_SIGNATURE or verification required, start a fresh session."
	classified := classifyTurn(submission.TurnInput{
		StopReason:      "",
		RPCError:        errors.New("request timed out"),
		AccumulatedText: prose,
		OpenText:        "",
	}, prose, prose, "", 0)
	res := classified.outcome

	// Assert the timeout fails without NonResumable, transientVerification, or verification URL enrichment.
	require.Error(t, res.Failure)
	require.Equal(t, "request timed out", res.Failure.Error())
	require.False(t, res.NonResumable)
	require.False(t, classified.transientVerification)
}

// TestClassifyTransientVerificationConditions verifies transientVerification needs no validation_url and resumability.
func TestClassifyTransientVerificationConditions(t *testing.T) {
	t.Parallel()

	// Arrange and act: classify verification failures with validation_url, with poison marker, and without either.
	withURL := classifyTurn(submission.TurnInput{
		StopReason:      "",
		RPCError:        errors.New(`VALIDATION_REQUIRED: {"validation_url":"https://accounts.google.com/v/1"}`),
		AccumulatedText: "",
		OpenText:        "",
	}, verificationRequiredNotice, "", "", 0)
	poisoned := classifyTurn(submission.TurnInput{
		StopReason:      "",
		RPCError:        errors.New("Verification Required: INVALID_THINKING_SIGNATURE"),
		AccumulatedText: "",
		OpenText:        "",
	}, verificationRequiredNotice, "", "", 0)
	transient := classifyTurn(submission.TurnInput{
		StopReason:      submission.StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: "",
		OpenText:        "",
	}, verificationRequiredNotice, "", "", 0)

	// Assert only resumable verification failure without validation_url is marked transientVerification.
	require.Error(t, withURL.outcome.Failure)
	require.False(t, withURL.transientVerification)
	require.Contains(t, withURL.outcome.Failure.Error(), "https://accounts.google.com/v/1")

	require.Error(t, poisoned.outcome.Failure)
	require.True(t, poisoned.outcome.NonResumable)
	require.False(t, poisoned.transientVerification)

	require.Error(t, transient.outcome.Failure)
	require.False(t, transient.outcome.NonResumable)
	require.True(t, transient.transientVerification)
}

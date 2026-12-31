//go:build !integration

package common

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestReplaceSecretsDeduplicatesLongestFirst verifies empty values are skipped and longer secrets match first.
func TestReplaceSecretsDeduplicatesLongestFirst(t *testing.T) {
	t.Parallel()

	// Arrange overlapping and duplicate secret values plus an empty entry.
	secrets := []string{"", "tok", "tok-extended", "tok"}
	raw := "seen tok-extended and tok"

	// Act by redacting without modifying the caller's slice order.
	got := ReplaceSecrets(raw, secrets, "[redacted]")

	// Assert longer secret was replaced intact without leaving a partial suffix, and input slice is unchanged.
	require.Equal(t, "seen [redacted] and [redacted]", got)
	require.Equal(t, []string{"", "tok", "tok-extended", "tok"}, secrets)
}

// TestSanitizeErrorPreservesUnchangedAndContextSentinels verifies unchanged errors stay intact
// and redacted errors preserve only safe context sentinels.
func TestSanitizeErrorPreservesUnchangedAndContextSentinels(t *testing.T) {
	t.Parallel()

	// Arrange a redactor and errors with unchanged text, plain secret text, and wrapped context sentinels.
	redact := func(text string) string {
		return strings.ReplaceAll(text, "raw-secret", "[redacted]")
	}
	unchanged := errors.New("harmless diagnostic")
	plainSecret := errors.New("leaked raw-secret")
	canceledSecret := fmt.Errorf("canceled raw-secret: %w", context.Canceled)
	deadlineSecret := fmt.Errorf("timeout raw-secret: %w", context.DeadlineExceeded)

	// Act by sanitizing nil, unchanged, plain, and context-wrapped errors.
	require.NoError(t, SanitizeError(nil, redact))
	gotUnchanged := SanitizeError(unchanged, redact)
	gotPlain := SanitizeError(plainSecret, redact)
	gotCanceled := SanitizeError(canceledSecret, redact)
	gotDeadline := SanitizeError(deadlineSecret, redact)

	// Assert unchanged error identity survives while redacted errors hide raw causes and keep context sentinels via Is.
	require.Equal(t, unchanged, gotUnchanged)
	require.Equal(t, "leaked [redacted]", gotPlain.Error())
	require.NoError(t, errors.Unwrap(gotPlain))
	require.NotErrorIs(t, gotPlain, context.Canceled)
	require.NotErrorIs(t, gotPlain, context.DeadlineExceeded)

	require.Equal(t, "canceled [redacted]: context canceled", gotCanceled.Error())
	require.ErrorIs(t, gotCanceled, context.Canceled)
	require.NotErrorIs(t, gotCanceled, context.DeadlineExceeded)
	require.NoError(t, errors.Unwrap(gotCanceled))

	require.Equal(t, "timeout [redacted]: context deadline exceeded", gotDeadline.Error())
	require.ErrorIs(t, gotDeadline, context.DeadlineExceeded)
	require.NotErrorIs(t, gotDeadline, context.Canceled)
	require.NoError(t, errors.Unwrap(gotDeadline))
}

package common

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
)

// ReplaceSecrets substitutes all non-empty secret values in text longest-first after deduplication.
func ReplaceSecrets(text string, secrets []string, replacement string) string {
	values := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if secret != "" {
			values = append(values, secret)
		}
	}
	if len(values) == 0 {
		return text
	}
	// Replace longer secrets first so shorter substrings cannot leave partial suffixes exposed.
	slices.SortFunc(values, func(a, b string) int {
		if diff := cmp.Compare(len(b), len(a)); diff != 0 {
			return diff
		}
		return cmp.Compare(a, b)
	})
	for _, secret := range slices.Compact(values) {
		text = strings.ReplaceAll(text, secret, replacement)
	}
	return text
}

// sanitizedError pairs a redacted message with safe context sentinel matches without unwrapping the raw cause.
type sanitizedError struct {
	// message holds the redacted error text.
	message string
	// canceled records whether the original error matched context.Canceled.
	canceled bool
	// deadlineExceeded records whether the original error matched context.DeadlineExceeded.
	deadlineExceeded bool
}

// Error returns the redacted diagnostic message.
func (e sanitizedError) Error() string {
	return e.message
}

// Is matches only safe context sentinels preserved from the original error.
func (e sanitizedError) Is(target error) bool {
	return (e.canceled && target == context.Canceled) ||
		(e.deadlineExceeded && target == context.DeadlineExceeded)
}

// SanitizeError applies redact to err's message, preserving unchanged errors and safe context sentinels.
func SanitizeError(err error, redact func(string) string) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	cleaned := redact(raw)
	if cleaned == raw {
		return err
	}
	return sanitizedError{
		message:          cleaned,
		canceled:         errors.Is(err, context.Canceled),
		deadlineExceeded: errors.Is(err, context.DeadlineExceeded),
	}
}

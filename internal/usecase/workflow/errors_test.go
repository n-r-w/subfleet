//go:build !integration

package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRecentFailures verifies operator logging and retention even when error logging is disabled.
//
//nolint:paralleltest // The process logger is shared.
func TestRecentFailures(t *testing.T) {
	// Arrange an error-only sink, with no database or catalog.
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	var log bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelError)
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{
		AddSource:   false,
		Level:       level,
		ReplaceAttr: nil,
	})))
	service := New(nil, nil, nil, nil)
	original := errors.New("source diagnostic")
	// Act through the identity failure reporting boundary.
	err := service.ReportIdentityFailure(t.Context(), fmt.Errorf("read failed: %w", original))
	// Assert logs and the API source retain both the context and cause.
	require.ErrorIs(t, err, original)
	require.Contains(t, log.String(), "read failed: source diagnostic")
	require.Equal(t, err.Error(), service.RecentFailures()[0].Message)
	// Act with a path error that echoes a misplaced credential.
	credential := "sfo_" + strings.Repeat("a", 64)
	err = service.ReportIdentityFailure(t.Context(), fmt.Errorf("open /work/%s: %w", credential, original))
	// Assert the retained diagnostic excludes the credential and preserves the underlying cause.
	require.ErrorIs(t, err, original)
	message := service.RecentFailures()[0].Message
	require.NotContains(t, message, credential)
	require.NotContains(t, log.String(), credential)
	require.Contains(t, message, "open /work/")
	require.Contains(t, message, original.Error())
	// Act by suppressing the log and filling the recent view beyond its limit.
	level.Set(slog.LevelError + 1)
	for i := range 21 {
		require.Error(t, service.ReportIdentityFailure(t.Context(), fmt.Errorf("storage failure %d", i)))
	}
	// Assert the latest twenty diagnostics remain, independent of the logging threshold.
	recent := service.RecentFailures()
	require.Len(t, recent, 20)
	require.Equal(t, "storage failure 20", recent[0].Message)
	require.Equal(t, "storage failure 1", recent[19].Message)
	require.NotContains(t, log.String(), "storage failure")
}

//go:build integration

package framing_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
)

// TestWriteFrameBoundedByContext verifies pipe writes fail promptly with ErrWriteFrame when a peer stops reading.
func TestWriteFrameBoundedByContext(t *testing.T) {
	t.Parallel()

	// Arrange an OS pipe whose reader never drains, and a payload larger than the kernel pipe buffer.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	bigPayload := map[string]string{"blob": strings.Repeat("x", 2<<20)}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer cancel()

	// Act by writing to the non-reading pipe under a short deadline.
	start := time.Now()
	writeErr := framing.WriteNotification(ctx, w, framing.MethodSessionCancel, bigPayload)
	elapsed := time.Since(start)

	// Assert the write failed within the bounded deadline and wrapped ErrWriteFrame.
	require.ErrorIs(t, writeErr, framing.ErrWriteFrame)
	require.Less(t, elapsed, 2*time.Second)
}

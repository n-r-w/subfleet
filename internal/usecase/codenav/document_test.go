//go:build !integration

package codenav

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLogicalText verifies positions use editor rows and preserve interior BOMs.
func TestLogicalText(t *testing.T) {
	t.Parallel()
	// Arrange a disk document with mixed line endings.
	const disk = "\uFEFFα\r\n\uFEFFb\rc"
	// Act on the complete snapshot.
	text := LogicalText(disk)
	// Assert the logical editor content.
	require.Equal(t, "α\n\uFEFFb\nc", text)
}

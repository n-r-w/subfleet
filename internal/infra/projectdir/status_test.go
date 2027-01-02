//go:build !integration

package projectdir

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestStatusInvalidNames rejects partial snapshots even when selecting a different file.
func TestStatusInvalidNames(t *testing.T) {
	t.Parallel()
	// Arrange porcelain records with names that cannot round-trip through JSON.
	const rename = "2 R. N... 100644 100644 100644 abc abc R100 new\x00old\xff\x00"

	// Act
	_, _, _, pathErr := parseStatus("/repo", "? bad\xff\x00", mo.None[string](), true)
	_, _, _, sourceErr := parseStatus("/repo", rename, mo.Some("other"), false)

	// Assert
	require.Error(t, pathErr)
	require.Error(t, sourceErr)
}

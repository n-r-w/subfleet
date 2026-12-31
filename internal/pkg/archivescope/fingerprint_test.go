//go:build !integration

package archivescope

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFingerprint produces deterministic order-independent SHA-256 digests without mutating inputs.
func TestFingerprint(t *testing.T) {
	t.Parallel()
	// Arrange identical root sets in different orders and a distinct set.
	a := []string{"root_2", "root_1", "root_3"}
	b := []string{"root_3", "root_1", "root_2"}
	other := []string{"root_1", "root_2"}

	// Act by computing digests without mutating caller slices.
	fpA := Fingerprint(a)
	fpB := Fingerprint(b)
	fpOther := Fingerprint(other)
	fpEmpty := Fingerprint(nil)

	// Assert digests are 64-char hex, order-independent, distinct across sets, and non-mutating.
	require.Len(t, fpA, 64)
	require.Equal(t, fpA, fpB)
	require.NotEqual(t, fpA, fpOther)
	require.NotEqual(t, fpA, fpEmpty)
	require.Len(t, fpEmpty, 64)
	require.Equal(t, []string{"root_2", "root_1", "root_3"}, a)
}

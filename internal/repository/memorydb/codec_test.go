//go:build !integration

package memorydb

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFTSExpression checks that syntax-like input is quoted as literal terms.
func TestFTSExpression(t *testing.T) {
	t.Parallel()
	// Arrange a mix of phrases, operator words, quotes, and punctuation.
	terms := []string{`a"b`, `OR`, `*`, `ёж`, ``, `two words`}
	// Act by building the SQLite MATCH expression.
	got := quoteFTSTerms(terms)
	// Assert that every surviving term is a literal rather than an operator.
	require.Equal(t, []string{`"a""b"`, `"OR"`, `"ёж"`, `"two words"`}, got)
}

// TestVectorCodec checks the portable representation and rejects invalid BLOB lengths.
func TestVectorCodec(t *testing.T) {
	t.Parallel()
	// Arrange a vector with independently known IEEE-754 encodings.
	input := []float32{1, -0.5}
	// Act by encoding and reading back the same vector.
	blob := encodeVector(input)
	output, err := decodeVector(blob, len(input))
	// Assert the on-disk bytes and decoded values.
	require.Equal(t, []byte{0, 0, 128, 63, 0, 0, 0, 191}, blob)
	require.NoError(t, err)
	require.Equal(t, input, output)
	// Act with a dimension inconsistent with the BLOB.
	_, err = decodeVector(blob, 3)
	// Assert there is no partial vector result.
	require.Error(t, err)
}

//go:build !integration

package memorydb

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLiteralFTSExpression covers guaranteed boundaries and conservative token selection.
func TestLiteralFTSExpression(t *testing.T) {
	t.Parallel()
	// Arrange probes with trusted and ambiguous token edges.
	for probe, want := range map[string]string{
		"word": "", "/pr": "", "/пр": "", "/abc": `"abc"*`,
		"left foo_foo/Привет café/č2": `"foo" "Привет" "café" "č2"*`,
		"a\x00bad ok\x00":             "", " x×y/abc中 def-": `"def"`,
		" x/": `"x"`, " /a🙂b": "",
	} {
		// Act and assert only mandatory terms constrain the posting list.
		require.Equal(t, want, literalFTSExpression(probe), probe)
	}
}

// TestLiteralLikePattern checks escaped literals and case folds SQLite cannot match.
func TestLiteralLikePattern(t *testing.T) {
	t.Parallel()
	// Arrange probes with and without usable literals.
	for probe, want := range map[string]string{
		"kKsSKſЖé": "", "ab\x00c": "", "AksKſЖ中🙂": "%A_____中🙂%",
		`%_\`: `%\%\_\\%`,
	} {
		// Act and assert wildcard positions preserve rune alignment.
		require.Equal(t, want, literalLikePattern(probe), probe)
	}
}

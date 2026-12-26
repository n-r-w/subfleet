//go:build !integration

package common

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

// TestStdoutLines verifies LF, CRLF, empty records, and a final record without LF.
func TestStdoutLines(t *testing.T) {
	t.Parallel()

	// Arrange records with mixed line endings, including an empty CRLF line.
	input := strings.NewReader("one\r\n\r\ntwo\nthree\r")
	var records []string

	// Act by reading to EOF.
	for line, err := range StdoutLines(input) {
		require.NoError(t, err)
		records = append(records, string(line))
	}

	// Assert EOF adds no record or read failure and all other lines retain their order.
	require.Equal(t, []string{"one", "", "two", "three"}, records)
}

// TestStdoutLinesReadFailure verifies that the final buffered data precedes the original read error.
func TestStdoutLinesReadFailure(t *testing.T) {
	t.Parallel()

	// Arrange a read fault after a complete line and an unterminated record.
	failure := errors.New("test stdout failure")
	input := io.MultiReader(strings.NewReader("first\nfinal"), iotest.ErrReader(failure))
	var records []string
	var readErrors []error

	// Act by reading until the source fails.
	for line, err := range StdoutLines(input) {
		if err != nil {
			require.Equal(t, []string{"first", "final"}, records)
			readErrors = append(readErrors, err)
			continue
		}
		records = append(records, string(line))
	}

	// Assert the failure is terminal and is returned without translation.
	require.Equal(t, []string{"first", "final"}, records)
	require.Len(t, readErrors, 1)
	require.Same(t, failure, readErrors[0])
}

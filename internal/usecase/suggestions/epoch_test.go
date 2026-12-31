//go:build !integration

package suggestions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSeed verifies bounded reseeding after rollover.
func TestSeed(t *testing.T) {
	t.Parallel()
	// Arrange a full seed window followed by one new settlement.
	var h History
	h.Title = "Topic"
	for _, letter := range "abcdef" {
		h.Turns = append(h.Turns, strings.Repeat(string(letter), 7<<10))
	}
	// Act when opening a fresh conversation.
	input := seed(h)
	// Assert a fresh title and intact recent turns in chronological order.
	require.LessOrEqual(t, len(input), lowWater)
	require.Contains(t, input, h.Title)
	require.NotContains(t, input, h.Turns[1])
	require.Less(t, strings.Index(input, h.Turns[2]), strings.Index(input, h.Turns[5]))
	require.Contains(t, input, h.Turns[2])
}

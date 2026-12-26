//go:build !integration

package submission

import (
	"testing"

	"github.com/stretchr/testify/require"

	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestCompactRefusesUnavailableThread checks that no RPC is needed to refuse an unqualified handle.
func TestCompactRefusesUnavailableThread(t *testing.T) {
	t.Parallel()
	// Arrange a submission state before thread acquisition.
	var s State
	var thread string
	s.Thread = &thread

	// Act by requesting compaction before the binding exists.
	err := s.Compact(t.Context(), t.Context())

	// Assert the caller sees a definite refusal rather than an ambiguous outcome.
	require.ErrorAs(t, err, new(uc.RefusalError))
	require.ErrorIs(t, err, uc.ErrStaleHandle)
}

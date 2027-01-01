//go:build !integration

package web

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCheckoutSelectors rejects conflicting and malformed selections before Git dispatch.
func TestCheckoutSelectors(t *testing.T) {
	t.Parallel()
	// Arrange both selector families.
	selectors := []func(string, *string, *string) (ReviewTarget, error){taskReviewTarget, projectReviewTarget}
	for _, selectTarget := range selectors {
		// Act and assert invalid selectors cannot silently choose the default checkout.
		for _, path := range []string{"", " ", "relative", "/bad\x00path"} {
			_, err := selectTarget("owner", nil, &path)
			require.Error(t, err)
		}
		_, err := selectTarget("owner", new("id"), new("/tree"))
		require.Error(t, err)
		// Act on a standalone live path.
		target, err := selectTarget("owner", nil, new("/tree"))
		// Assert the exact path is preserved.
		require.NoError(t, err)
		require.Equal(t, "/tree", target.WorktreePath.OrEmpty())
	}
}

//go:build !integration

package launch

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPinnedCoordinator verifies the embedded distribution's license and source provenance.
func TestPinnedCoordinator(t *testing.T) {
	t.Parallel()
	// Arrange the reviewed upstream revision.
	const revision = "325a180e73c3adabe46cdf4ae0528d96565d8103"

	// Act by separating the license notice from the module body.
	header, _, found := strings.Cut(coordinatorSource, "*/")

	// Assert the pinned license and source revision are present.
	require.True(t, found)
	require.Contains(t, header, "MIT License")
	require.Contains(t, header, "Copyright (c) 2026 Roman Nikulenkov")
	require.Contains(t, header, "Source git revision: "+revision+"\n")
}

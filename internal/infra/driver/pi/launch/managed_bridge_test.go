//go:build !integration

package launch

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPinnedCoordinator verifies the embedded distribution's provenance and standalone ESM contract.
func TestPinnedCoordinator(t *testing.T) {
	t.Parallel()
	// Arrange the provenance and export list for the reviewed upstream revision.
	const revision = "b8655586e626fdc10c7fa57f26968b38c28473a3"
	exports := []string{
		"RPC_BACKGROUND_COORDINATOR_CHANNEL",
		"RPC_BACKGROUND_COORDINATOR_VERSION",
		"getOrCreateRpcBackgroundCoordinator",
	}

	// Act by separating the license notice and extracting the runtime export declarations.
	header, source, found := strings.Cut(coordinatorSource, "*/")
	match := regexp.MustCompile(`(?s)\bexport\s*\{([^}]*)\}\s*;\s*$`).FindStringSubmatch(source)

	// Assert the pinned license, source revision, zero dependencies, and exact public exports.
	require.True(t, found)
	require.Contains(t, header, "MIT License")
	require.Contains(t, header, "Copyright (c) 2026 Roman Nikulenkov")
	require.Contains(t, header, "Source git revision: "+revision+"\n")
	require.NotRegexp(t, `\b(?:import|require)\b`, source)
	require.Len(t, match, 2)
	require.Equal(t, exports, strings.Fields(strings.ReplaceAll(match[1], ",", " ")))
}

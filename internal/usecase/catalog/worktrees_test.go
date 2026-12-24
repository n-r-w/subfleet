//go:build !integration

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestWorktreeBranchPrefix reads the prefix of each successive catalog publication.
func TestWorktreeBranchPrefix(t *testing.T) {
	t.Parallel()
	// Arrange successive validated snapshots.
	initial, candidate := config.Config{}, config.Config{}
	initial.WorktreeBranchPrefix, candidate.WorktreeBranchPrefix = "wt/", "updated/"
	// Act by publishing the initial snapshot.
	service := New(initial, nil)
	// Assert the initial prefix is active.
	require.Equal(t, "wt/", service.WorktreeBranchPrefix())
	// Act by publishing a replacement snapshot.
	service.Publish(candidate)
	// Assert the prefix updates with the publication.
	require.Equal(t, "updated/", service.WorktreeBranchPrefix())
}

//go:build !integration

package session

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
)

// TestLaunchRejectionKeepsCatalogCause checks that translating a launch rejection preserves the whole catalog error.
func TestLaunchRejectionKeepsCatalogCause(t *testing.T) {
	t.Parallel()
	// Arrange a catalog rejection with an original nested cause.
	cause := errors.New("original policy failure")
	diagnostic := fmt.Errorf("select launch: %w", cause)
	launch := LaunchRoleUnavailable.WithCause(diagnostic)

	// Act by translating the rejection for the delegation consumer.
	err := classifyLaunchRejection(launch)

	// Assert the launch and original cause both remain available with the unchanged diagnostic.
	require.Equal(t, mcp.UnavailableRole.WithCause(launch), err)
	require.EqualError(t, err, diagnostic.Error())
	require.ErrorIs(t, err, launch)
	require.ErrorIs(t, err, cause)
}

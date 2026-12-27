//go:build !integration

package orchestrator

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestResolveManagedRootLookup verifies the managed policy lookup retains durable results and errors.
func TestResolveManagedRootLookup(t *testing.T) {
	t.Parallel()
	// Arrange a verified owner with an excluded project followed by an unavailable registry.
	ctx := t.Context()
	repo := NewMockRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, time.Now)
	cause := errors.New("registry unavailable")
	gomock.InOrder(
		repo.EXPECT().ReadManagedRoot(ctx, "orch-1").Return("project", true, nil),
		repo.EXPECT().ReadManagedRoot(ctx, "orch-1").Return("", false, cause),
	)

	// Act and assert the stored policy and failure are returned unchanged.
	key, excluded, err := svc.ResolveManagedRoot(ctx, "orch-1")
	require.NoError(t, err)
	require.Equal(t, "project", key)
	require.True(t, excluded)
	_, _, err = svc.ResolveManagedRoot(ctx, "orch-1")
	require.ErrorIs(t, err, cause)
}

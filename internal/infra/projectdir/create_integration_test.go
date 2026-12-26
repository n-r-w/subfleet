//go:build integration

package projectdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
)

// TestCreateProjectDirectory keeps partial work private and never replaces an existing destination.
func TestCreateProjectDirectory(t *testing.T) {
	t.Parallel()
	// Arrange a sibling path and a simulated checkout that has written some content.
	parent := t.TempDir()
	dest := filepath.Join(parent, "demo")
	s := New(hostfile.New())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Act by canceling as the checkout returns.
	err := s.CreateProjectDirectory(ctx, dest, func(path string) error {
		require.NoError(t, os.WriteFile(filepath.Join(path, "partial"), nil, 0o600))
		cancel()
		return nil
	})
	// Assert cancellation leaves no files or staging directory.
	require.ErrorIs(t, err, context.Canceled)
	entries, err := os.ReadDir(parent)
	require.NoError(t, err)
	require.Empty(t, entries)
	// Act while another process creates even an empty directory at the destination.
	err = s.CreateProjectDirectory(t.Context(), dest, func(path string) error {
		require.NoError(t, os.WriteFile(filepath.Join(path, "mine"), nil, 0o600))
		return os.Mkdir(dest, 0o700)
	})
	// Assert publication did not replace the other directory and retry skips preparation.
	require.ErrorIs(t, err, os.ErrExist)
	entries, err = os.ReadDir(dest)
	require.NoError(t, err)
	require.Empty(t, entries)
	require.ErrorIs(
		t,
		s.CreateProjectDirectory(t.Context(), dest, func(string) error { return errors.New("unexpected preparation") }),
		os.ErrExist,
	)
}

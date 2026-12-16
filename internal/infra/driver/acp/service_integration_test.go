//go:build integration

package acp_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
)

// TestServiceSweepStaleArtifacts verifies SweepStaleArtifacts delegates to profiles implementing StartupCleaner.
func TestServiceSweepStaleArtifacts(t *testing.T) {
	t.Parallel()

	// Arrange a non-existent Antigravity logs directory first.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	svcMissing := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic:     generic.Registration(),
		driver.Antigravity: antigravity.Registration(missingDir),
	}, "test")

	// Act and Assert on non-existent directory.
	require.NoError(t, svcMissing.SweepStaleArtifacts(t.Context()))

	// Arrange an existing logs directory with stale files and a subdirectory.
	logsDir := t.TempDir()
	staleFile := filepath.Join(logsDir, "stale.log")
	subDir := filepath.Join(logsDir, "nested")
	require.NoError(t, os.WriteFile(staleFile, []byte("old"), 0o600))
	require.NoError(t, os.Mkdir(subDir, 0o700))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic:     generic.Registration(),
		driver.Antigravity: antigravity.Registration(logsDir),
	}, "test")

	// Act by running startup cleanup.
	require.NoError(t, svc.SweepStaleArtifacts(t.Context()))

	// Assert stale file is deleted while subdirectory remains intact.
	_, err := os.Stat(staleFile)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(subDir)
	require.NoError(t, err)
}

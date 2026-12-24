//go:build integration

package proc

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// TestRunCapturedUsesBackendPath verifies that a probe with configured PATH never falls back to the daemon.
func TestRunCapturedUsesBackendPath(t *testing.T) {
	// Arrange competing executables and an empty search directory.
	bin, daemonDir, backendDir := arrangeCompetingExecutables(t)
	t.Setenv("PATH", daemonDir)
	emptyDir := t.TempDir()

	// Act by capturing a bare executable with a configured PATH.
	out, err := RunCaptured(t.Context(), bin, nil, "", map[string]string{"PATH": backendDir}, 10*time.Second)

	// Assert the executable and its inherited PATH both come from the backend.
	require.NoError(t, err)
	require.Equal(t, "backend "+backendDir+"\n", out.Stdout)

	// Act with a configured PATH that cannot find the executable.
	out, err = RunCaptured(t.Context(), bin, nil, "", map[string]string{"PATH": emptyDir}, 10*time.Second)

	// Assert that the executable on the daemon PATH did not run.
	require.Error(t, err)
	require.Empty(t, out.Stdout)
}

// TestStartProcessUsesBackendPath verifies that a stdio launch with configured PATH never falls back to the daemon.
func TestStartProcessUsesBackendPath(t *testing.T) {
	// Arrange competing executables on the daemon and backend PATHs.
	bin, daemonDir, backendDir := arrangeCompetingExecutables(t)
	t.Setenv("PATH", daemonDir)

	// Act by starting a bare executable with a configured PATH.
	p, err := StartProcess(t.Context(), bin, "stdio", bin, "", nil, map[string]string{"PATH": backendDir}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	out, err := io.ReadAll(p.Output)

	// Assert the executable and its inherited PATH both come from the backend.
	require.NoError(t, err)
	require.Equal(t, "backend "+backendDir+"\n", string(out))

	// Act with an explicitly empty PATH.
	missing, err := StartProcess(t.Context(), bin, "stdio", bin, "", nil, map[string]string{"PATH": ""}, nil)
	if missing != nil {
		t.Cleanup(func() { require.NoError(t, missing.Close()) })
	}

	// Assert that the daemon executable was not launched.
	require.Error(t, err)
	require.Nil(t, missing)
}

// arrangeCompetingExecutables installs same-named executables with distinct output on both search paths.
func arrangeCompetingExecutables(t *testing.T) (string, string, string) {
	t.Helper()
	const bin = "subfleet-path-fixture"
	daemonDir, backendDir := t.TempDir(), t.TempDir()
	require.NoError(t, testfs.WriteExecutable(filepath.Join(daemonDir, bin), []byte("#!/bin/sh\necho daemon\n")))
	require.NoError(
		t,
		testfs.WriteExecutable(filepath.Join(backendDir, bin), []byte("#!/bin/sh\necho backend \"$PATH\"\n")),
	)
	return bin, daemonDir, backendDir
}

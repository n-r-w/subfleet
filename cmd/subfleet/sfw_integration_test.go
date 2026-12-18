//go:build integration

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// TestSFWDispatch verifies executable selection and transparent process dispatch from a project directory.
func TestSFWDispatch(t *testing.T) {
	t.Parallel()

	const (
		launcherName = "sfw"
		binaryName   = "subfleet"
		fixture      = "#!/bin/sh\nprintf '%s\\n' \"$0\" \"$PWD\"\nfor arg do printf '<%s>\\n' \"$arg\"; done\nexit 37\n"
		viaPATH      = `exec sfw "$@"`
		pathEnv      = "PATH="
		wantArgs     = "<watch>\n<--agent>\n<team name>\n<>\n<*>\n"
		executable   = 0o755
	)

	// Arrange a launcher, two candidate binaries, and an unrelated project with its own decoy.
	launcher, err := os.ReadFile(filepath.Join("..", "..", "scripts", launcherName))
	require.NoError(t, err)
	root := t.TempDir()
	tools := filepath.Join(root, "local tools")
	pathBin := filepath.Join(root, "path bin")
	project := filepath.Join(root, "project")
	for _, dir := range []string{tools, pathBin, project} {
		require.NoError(t, os.Mkdir(dir, executable))
	}
	project, err = filepath.EvalSymlinks(project)
	require.NoError(t, err)
	sfw := filepath.Join(tools, launcherName)
	sibling := filepath.Join(tools, binaryName)
	fallback := filepath.Join(pathBin, binaryName)
	require.NoError(t, testfs.WriteExecutable(sfw, launcher))
	for _, path := range []string{sibling, fallback, filepath.Join(project, binaryName)} {
		require.NoError(t, testfs.WriteExecutable(path, []byte(fixture)))
	}

	// Act by PATH with both candidates available and the fallback directory first.
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", viaPATH, launcherName, "--agent", "team name", "", "*")
	cmd.Dir = project
	cmd.Env = []string{pathEnv + pathBin + string(os.PathListSeparator) + tools}
	output, err := cmd.CombinedOutput()

	// Assert the sibling won and received the exact project, arguments, and exit status.
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "%s", output)
	require.Equal(t, 37, exit.ExitCode())
	require.Equal(t, sibling+"\n"+project+"\n"+wantArgs, string(output))

	// Arrange a directory in place of the sibling executable.
	require.NoError(t, os.Remove(sibling))
	require.NoError(t, os.Mkdir(sibling, executable))

	// Act by pathname from the project directory.
	cmd = exec.CommandContext(t.Context(), sfw, "--agent", "team name", "", "*")
	cmd.Dir = project
	cmd.Env = []string{pathEnv + pathBin}
	output, err = cmd.CombinedOutput()

	// Assert the PATH candidate won with identical arguments, directory, and exit status.
	require.ErrorAs(t, err, &exit, "%s", output)
	require.Equal(t, 37, exit.ExitCode())
	require.Equal(t, fallback+"\n"+project+"\n"+wantArgs, string(output))

	// Arrange for neither executable candidate to be available.
	require.NoError(t, os.Remove(fallback))

	// Act from the project with no arguments.
	cmd = exec.CommandContext(t.Context(), sfw)
	cmd.Dir = project
	cmd.Env = []string{pathEnv + pathBin}
	output, err = cmd.CombinedOutput()

	// Assert a command-not-found error rather than executing the project decoy.
	require.ErrorAs(t, err, &exit, "%s", output)
	require.Equal(t, 127, exit.ExitCode())
	require.Contains(t, string(output), binaryName)
}

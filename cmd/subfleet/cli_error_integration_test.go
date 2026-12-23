//go:build integration

package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Command and option names used to exercise the CLI contract.
const (
	serveCommand        = "serve"
	configFlag          = "config"
	mcpCommand          = "mcp"
	removedWatchCommand = "watch"
	setupCommand        = "setup"
)

// TestCLIErrorOutput checks that diagnostics and explicit help use stderr without affecting protocol stdout.
func TestCLIErrorOutput(t *testing.T) {
	t.Parallel()
	const separator = "--"
	if i := slices.Index(os.Args, separator); i >= 0 {
		os.Args = os.Args[i:]
		main()
		os.Exit(0)
	}

	exe, err := os.Executable()
	require.NoError(t, err)
	runCLI := func(t *testing.T, args ...string) (string, string, error) {
		t.Helper()
		childArgs := append([]string{"-test.run=^TestCLIErrorOutput$", separator}, args...)
		cmd := exec.CommandContext(t.Context(), exe, childArgs...)
		cmd.Env = append(cmd.Environ(), raceChildEnv())
		if len(args) == 1 && args[0] == mcpCommand {
			cmd.Env = append(cmd.Environ(), "SUBFLEET_SESSION_ID=")
		}
		if dir := os.Getenv("SUBFLEET_TEST_CLIENT_COVERDIR"); dir != "" && testing.CoverMode() != "" {
			cmd.Env = append(cmd.Environ(), "GOCOVERDIR="+dir)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}

	// Arrange a missing configuration whose path has literal quotes that must remain readable.
	args := []string{serveCommand, "--config", filepath.Join(t.TempDir(), `missing "config".yaml`)}
	cause := run(t.Context(), args, io.Discard, io.Discard)
	require.Error(t, cause)

	// Act through the CLI entry point in a child process so its exit status is observable.
	stdout, stderr, err := runCLI(t, args...)

	// Assert the failure is readable verbatim and cannot pollute protocol output.
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 1, exit.ExitCode())
	require.Empty(t, stdout)
	require.Equal(t, cause.Error()+"\n", stderr)

	// Act with an explicitly empty session variable and the default address.
	stdout, stderr, err = runCLI(t, mcpCommand)
	// Assert the bridge fails before stdio activity or connection attempts.
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 1, exit.ExitCode())
	require.Empty(t, stdout)
	require.Contains(t, stderr, "SUBFLEET_SESSION_ID")

	// Act by requesting help for the removed terminal monitor without starting a daemon.
	stdout, stderr, err = runCLI(t, removedWatchCommand, "--help")
	// Assert the CLI rejects the removed command rather than dispatching to its help.
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 1, exit.ExitCode())
	require.Empty(t, stdout)
	require.Contains(t, stderr, removedWatchCommand)

	// Arrange root help aliases to verify help prints on stderr with exit 0 and empty stdout.
	for _, arg := range []string{"-h", "--help"} {
		t.Run("root/"+arg, func(t *testing.T) {
			t.Parallel()
			// Act through the CLI entry point with the root help flag.
			stdout, stderr, err := runCLI(t, arg)

			// Assert stdout stays empty and root help lists the subcommands on stderr.
			require.NoError(t, err)
			require.Empty(t, stdout)
			for _, command := range []string{serveCommand, mcpCommand, setupCommand, hookCommand} {
				require.Contains(t, stderr, command)
			}
			require.NotContains(t, stderr, removedWatchCommand)
		})
	}

	// Arrange an invalid flag and both help aliases for every subcommand.
	for _, command := range []string{serveCommand, mcpCommand, setupCommand, hookCommand} {
		for _, arg := range []string{"--not-an-option", "-h", "--help"} {
			t.Run(command+"/"+arg, func(t *testing.T) {
				t.Parallel()
				// Act before starting the daemon or connecting a client.
				stdout, stderr, err := runCLI(t, command, arg)

				// Assert stdout stays empty and the invalid flag is reported exactly once.
				require.Empty(t, stdout)
				if arg == "--not-an-option" {
					var exit *exec.ExitError
					require.ErrorAs(t, err, &exit)
					require.Equal(t, 1, exit.ExitCode())
					require.Equal(t, 1, strings.Count(stderr, "--not-an-option"))
					return
				}
				// Assert explicit help succeeds and prints the command's flag usage on stderr.
				require.NoError(t, err)
				require.Contains(t, stderr, "Usage: "+appName+" "+command)
				switch command {
				case serveCommand:
					require.Contains(t, stderr, configFlagDescription)
				case mcpCommand:
					require.Contains(t, stderr, "--url")
					require.Contains(t, stderr, "http://127.0.0.1:7337")
					for _, excluded := range []string{"?agent=", "?delegated=", "--agent", "--list-themes", "--theme"} {
						require.NotContains(t, stderr, excluded)
					}
				case hookCommand:
					require.Contains(t, stderr, urlFlagDescription)
				case setupCommand:
					require.Contains(t, stderr, configDirFlagDescription)
				}
			})
		}
	}

	// Arrange version flag aliases to verify they print the version on stdout and exit cleanly.
	for _, arg := range []string{"-v", "--version"} {
		t.Run("version/"+arg, func(t *testing.T) {
			t.Parallel()
			// Act through the CLI entry point with the version flag.
			stdout, stderr, err := runCLI(t, arg)

			// Assert the resolved version is printed on stdout with exit 0 and empty stderr.
			require.NoError(t, err)
			require.Equal(t, currentVersion()+"\n", stdout)
			require.Empty(t, stderr)
		})
	}
}

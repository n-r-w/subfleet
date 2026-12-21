//go:build integration

package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestServeConfigPrecedence checks that the serve flag overrides the environment path.
func TestServeConfigPrecedence(t *testing.T) {
	// Arrange two isolated YAML files with distinct validation errors, before any state or listener can be opened.
	const (
		configEnv  = "SUBFLEET_CONFIG"
		envError   = "env_only_setting"
		cliError   = "cli_only_setting"
		yamlPrefix = "server: {port: 0, state_dir: state, "
		yamlSuffix = ": true}\n"
	)
	dir := t.TempDir()
	envPath := filepath.Join(dir, "env.yaml")
	cliPath := filepath.Join(dir, "cli.yaml")
	require.NoError(t, os.WriteFile(envPath, []byte(yamlPrefix+envError+yamlSuffix), 0o600))
	require.NoError(t, os.WriteFile(cliPath, []byte(yamlPrefix+cliError+yamlSuffix), 0o600))
	t.Setenv(configEnv, envPath)

	// Act through the command runner, with and without the explicit config flag.
	envErr := run(t.Context(), []string{serveCommand}, io.Discard, io.Discard)
	cliErr := run(t.Context(), []string{serveCommand, "--" + configFlag, cliPath}, io.Discard, io.Discard)

	// Assert each invocation validates the selected file.
	require.ErrorContains(t, envErr, envError)
	require.ErrorContains(t, cliErr, cliError)
}

// TestServeLogsVersionAtStartup checks that a cold boot creates state and logs the address and build version.
func TestServeLogsVersionAtStartup(t *testing.T) {
	t.Parallel()

	// Arrange an ephemeral listener with no state directory and a pipe to observe readiness.
	const (
		stateDir        = "state"
		databaseFile    = "subfleet.db"
		configYAML      = "server: {port: 0, state_dir: " + stateDir + "}\n"
		startupWatchdog = 20 * time.Second
	)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "subfleet.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(configYAML), 0o600))
	statePath := filepath.Join(dir, stateDir)
	dbPath := filepath.Join(statePath, databaseFile)
	require.NoDirExists(t, statePath)
	require.NoFileExists(t, dbPath)
	ctx, cancel := context.WithTimeout(t.Context(), startupWatchdog)
	defer cancel()
	logReader, logWriter := io.Pipe()
	done := make(chan error, 1)

	// Act by launching serve and canceling it as soon as the listening log event is written.
	go func() {
		done <- run(ctx, []string{serveCommand, "--" + configFlag, cfgPath}, io.Discard, logWriter)
		_ = logWriter.Close()
	}()
	var startupLine string
	scanner := bufio.NewScanner(logReader)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, `msg="`+listening+`"`) {
			startupLine = line
			cancel()
			break
		}
	}
	_, _ = io.Copy(io.Discard, logReader)
	require.NoError(t, logReader.Close())
	require.NoError(t, scanner.Err())
	require.NoError(t, <-done)

	// Assert startup created the database and reported the address and resolved build version.
	require.FileExists(t, dbPath)
	require.Contains(t, startupLine, `msg="`+listening+`" address=`)
	require.Contains(t, startupLine, "version="+currentVersion())
}

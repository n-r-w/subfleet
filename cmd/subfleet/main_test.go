//go:build integration

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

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
	envErr := run(t.Context(), []string{serveCommand}, io.Discard)
	cliErr := run(t.Context(), []string{serveCommand, "--" + configFlag, cliPath}, io.Discard)

	// Assert each invocation validates the selected file.
	require.ErrorContains(t, envErr, envError)
	require.ErrorContains(t, cliErr, cliError)
}

//go:build integration

// Package watch runs the monitor in test-owned terminals and interprets their output.
package watch

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

const (
	watchGitNoSystem = "GIT_CONFIG_NOSYSTEM=1"       // watchGitNoSystem disables system Git settings in watch fixtures.
	watchGitNoGlobal = "GIT_CONFIG_GLOBAL=/dev/null" // watchGitNoGlobal excludes the operator's Git settings.
)

// InitCheckout initializes a private Git checkout without reading user Git settings.
func InitCheckout(ctx context.Context, root string) error {
	const git, init, quiet, noTemplates = "git", "init", "--quiet", "--template="
	cmd := exec.CommandContext(ctx, git, init, quiet, noTemplates)
	cmd.Dir = root
	cmd.Env = watchGitEnvironment(cmd.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("initialize private watch checkout: %w: %s", err, out)
	}
	return nil
}

// watchGitEnvironment keeps inherited Git overrides from redirecting reads or writes outside fixture projects.
func watchGitEnvironment(env []string) []string {
	const gitPrefix = "GIT_"
	return append(slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, gitPrefix) }),
		watchGitNoSystem, watchGitNoGlobal)
}

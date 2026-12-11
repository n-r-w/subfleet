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
	return runGit(ctx, root, "init", "--quiet", "--template=")
}

// AddWorktree creates a detached worktree in the private fixture repository.
func AddWorktree(ctx context.Context, root, cwd string) error {
	if err := runGit(ctx, root, "-c", "user.name=Watch Fixture", "-c", "user.email=watch@example.test",
		"commit", "--quiet", "--allow-empty", "-m", "Initialize watch fixture"); err != nil {
		return err
	}
	return runGit(ctx, root, "worktree", "add", "--quiet", "--detach", cwd)
}

// RemoveWorktree removes the detached fixture worktree after its session stops.
func RemoveWorktree(ctx context.Context, root, cwd string) error {
	return runGit(ctx, root, "worktree", "remove", "--force", cwd)
}

// runGit executes Git in the private fixture without reading the operator's Git settings.
func runGit(ctx context.Context, root string, args ...string) error {
	const git = "git"
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Dir = root
	cmd.Env = watchGitEnvironment(cmd.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("run Git in private watch checkout: %w: %s", err, out)
	}
	return nil
}

// watchGitEnvironment keeps inherited Git overrides from redirecting reads or writes outside fixture projects.
func watchGitEnvironment(env []string) []string {
	const gitPrefix = "GIT_"
	return append(slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, gitPrefix) }),
		watchGitNoSystem, watchGitNoGlobal)
}

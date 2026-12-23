//go:build integration

package harness

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// Git fixture settings isolate commands from the system and user configuration.
const (
	fixtureGitNoSystem = "GIT_CONFIG_NOSYSTEM=1"
	fixtureGitNoGlobal = "GIT_CONFIG_GLOBAL=/dev/null"
)

// Git arguments initialize a private repository and create or remove a detached worktree.
const (
	gitInit           = "init"
	gitCommit         = "commit"
	gitWorktree       = "worktree"
	gitWorktreeAdd    = "add"
	gitWorktreeRemove = "remove"
	fixtureGitName    = "user.name=Git Fixture"
	fixtureGitEmail   = "user.email=fixture@example.test"
	fixtureGitCommit  = "Initialize Git fixture"
)

// InitCheckout initializes a private Git checkout without reading user Git settings.
func InitCheckout(ctx context.Context, root string) error {
	return runGit(ctx, root, gitInit, "--quiet", "--template=")
}

// AddWorktree creates a detached worktree in the private fixture repository.
func AddWorktree(ctx context.Context, root, cwd string) error {
	if err := runGit(ctx, root, "-c", fixtureGitName, "-c", fixtureGitEmail,
		gitCommit, "--quiet", "--allow-empty", "-m", fixtureGitCommit); err != nil {
		return err
	}
	return runGit(ctx, root, gitWorktree, gitWorktreeAdd, "--quiet", "--detach", cwd)
}

// RemoveWorktree removes the detached fixture worktree after its session stops.
func RemoveWorktree(ctx context.Context, root, cwd string) error {
	return runGit(ctx, root, gitWorktree, gitWorktreeRemove, "--force", cwd)
}

// runGit executes Git in the private fixture without reading the operator's Git settings.
func runGit(ctx context.Context, root string, args ...string) error {
	const git = "git"
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Dir = root
	cmd.Env = fixtureGitEnvironment(cmd.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("run Git in private fixture checkout: %w: %s", err, out)
	}
	return nil
}

// fixtureGitEnvironment keeps inherited Git overrides from redirecting reads or writes outside fixture projects.
func fixtureGitEnvironment(env []string) []string {
	const gitPrefix = "GIT_"
	return append(slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, gitPrefix) }),
		fixtureGitNoSystem, fixtureGitNoGlobal)
}

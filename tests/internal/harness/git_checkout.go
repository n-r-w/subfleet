//go:build integration

package harness

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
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
	gitInit             = "init"
	gitInitialBranch    = "--initial-branch"
	gitConfig           = "config"
	gitAdd              = "add"
	gitEndOptions       = "--"
	gitCommit           = "commit"
	gitWorktree         = "worktree"
	gitWorktreeAdd      = "add"
	gitWorktreeRemove   = "remove"
	gitUserNameKey      = "user.name"
	gitUserEmailKey     = "user.email"
	gitCommitGPGSignKey = "commit.gpgsign"
	gitFalse            = "false"
	fixtureGitAuthor    = "Git Fixture"
	fixtureGitAddress   = "fixture@example.test"
	fixtureGitName      = gitUserNameKey + "=" + fixtureGitAuthor
	fixtureGitEmail     = gitUserEmailKey + "=" + fixtureGitAddress
	fixtureGitCommit    = "Initialize Git fixture"
)

// InitCheckout initializes a private Git checkout with deterministic local author settings.
func InitCheckout(ctx context.Context, root, branch string) error {
	args := []string{gitInit, "--quiet", "--template="}
	if branch != "" {
		args = append(args, gitInitialBranch, branch)
	}
	if err := runGit(ctx, root, args...); err != nil {
		return err
	}
	// Persist author identity and disable signing in the fixture repo so daemon Git commits do not depend on host config.
	for _, setting := range [][2]string{
		{gitUserNameKey, fixtureGitAuthor},
		{gitUserEmailKey, fixtureGitAddress},
		{gitCommitGPGSignKey, gitFalse},
	} {
		if err := runGit(ctx, root, gitConfig, setting[0], setting[1]); err != nil {
			return err
		}
	}
	return nil
}

// StageFile adds a path from the private checkout to its index.
func StageFile(ctx context.Context, root, path string) error {
	if !filepath.IsLocal(path) {
		return fmt.Errorf("invalid Git fixture path %q", path)
	}
	const literalPathspecs = "--literal-pathspecs"
	return runGit(ctx, root, literalPathspecs, gitAdd, gitEndOptions, path)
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
	_, err := GitOutput(ctx, root, args...)
	return err
}

// GitOutput runs a Git fixture command and returns its combined diagnostic or output.
func GitOutput(ctx context.Context, root string, args ...string) (string, error) {
	const git = "git"
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Dir = root
	cmd.Env = fixtureGitEnvironment(cmd.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("run Git in private fixture checkout: %w: %s", err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

// fixtureGitEnvironment keeps inherited Git overrides from redirecting reads or writes outside fixture projects.
func fixtureGitEnvironment(env []string) []string {
	const gitPrefix = "GIT_"
	return append(slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, gitPrefix) }),
		fixtureGitNoSystem, fixtureGitNoGlobal)
}

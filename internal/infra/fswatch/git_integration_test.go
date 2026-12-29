//go:build integration && (darwin || linux)

package fswatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestGitControlPaths observes actual mutations in a separate common Git directory and linked worktree.
func TestGitControlPaths(t *testing.T) {
	t.Parallel()
	// Arrange a repository with an explicit .git control root and a linked worktree with private metadata.
	base := physicalTemp(t)
	common, checkout, linked := filepath.Join(
		base,
		".git",
	), filepath.Join(
		base,
		"checkout",
	), filepath.Join(
		base,
		"linked",
	)
	runGit(t, base, "init", "-b", "main", "--separate-git-dir", common, checkout)
	runGit(t, checkout, "commit", "--allow-empty", "-m", "initial")
	runGit(t, checkout, "worktree", "add", "-b", "topic", linked, "HEAD")
	private := runGit(t, linked, "rev-parse", "--absolute-git-dir")
	s := startWatcher(t, Config{})
	privateTarget := watchTarget(private, liveworkspace.WatchModeRecursive)
	commonTarget := watchTarget(common, liveworkspace.WatchModeRecursive)
	commonTarget.SkipDir = func(rel string) bool { return rel == "worktrees" || rel == "objects" || rel == "logs" }
	require.NoError(t, s.Apply(privateTarget))
	awaitKind(t, s, privateTarget, liveworkspace.WatchReady)
	require.NoError(t, s.Apply(commonTarget))
	awaitKind(t, s, commonTarget, liveworkspace.WatchReady)

	// Act and assert: stage and commit update the private index and the shared branch ref respectively.
	require.NoError(t, os.WriteFile(filepath.Join(linked, "tracked.txt"), []byte("content"), 0o600))
	runGit(t, linked, "add", "tracked.txt")
	awaitPath(t, s, privateTarget, filepath.Join(private, "index"))
	runGit(t, linked, "commit", "-m", "add tracked file")
	awaitPath(t, s, commonTarget, filepath.Join(common, "refs", "heads", "topic"))

	// Act and assert: packed refs and soft reset each reach their corresponding control scope.
	runGit(t, linked, "pack-refs", "--all")
	awaitPath(t, s, commonTarget, filepath.Join(common, "packed-refs"))
	runGit(t, linked, "reset", "--soft", "HEAD^")
	awaitPath(t, s, privateTarget, filepath.Join(private, "ORIG_HEAD"))
	runGit(t, linked, "switch", "-c", "next")
	awaitPath(t, s, privateTarget, filepath.Join(private, "HEAD"))
}

// runGit executes a fixture mutation without reading user signing, hooks or repository defaults.
func runGit(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	flags := []string{
		"-C", cwd, "-c", "user.name=Watcher", "-c", "user.email=watcher@example.com", "-c",
		"commit.gpgSign=false", "-c", "core.hooksPath=" + os.DevNull,
	}
	cmd := exec.CommandContext(t.Context(), "git", append(flags, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%v: %s", args, output)
	return strings.TrimSpace(string(output))
}

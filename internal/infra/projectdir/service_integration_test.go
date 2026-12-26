//go:build integration

package projectdir

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
	"github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestResolveWorkingDirectory checks physical paths and preserves filesystem failures.
func TestResolveWorkingDirectory(t *testing.T) {
	t.Parallel()
	// Arrange an absolute real directory, a symlink, and a regular file.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	alias := filepath.Join(t.TempDir(), "working-alias")
	require.NoError(t, os.Symlink(dir, alias))
	file := filepath.Join(dir, "not-a-directory")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	denied := filepath.Join(dir, "missing-secret")
	svc := New(hostfile.New(func(path string) bool { return path == denied }))
	// Act and assert each requested path's physical path or original error.
	for _, path := range []string{dir, alias} {
		physical, resolveErr := svc.ResolveWorkingDirectory(path)
		require.NoError(t, resolveErr)
		require.Equal(t, dir, physical)
	}
	_, err = svc.ResolveWorkingDirectory(filepath.Join(dir, "missing"))
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "resolve working directory")
	_, err = svc.ResolveWorkingDirectory(file)
	require.ErrorContains(t, err, "is not a directory")
	_, err = svc.ResolveWorkingDirectory("relative")
	require.EqualError(t, err, "cwd must be an absolute directory")
	// Act on a denied path which would otherwise reach a missing component.
	_, err = svc.ResolveWorkingDirectory(denied)
	// Assert policy rejects it before any probe reports it missing.
	require.ErrorIs(t, err, workspace.ErrWorkingDirectoryProtected)
	require.NotErrorIs(t, err, os.ErrNotExist)
}

// TestResolveSearchOnlyDirectory checks that obtaining the physical path requires no directory read access.
func TestResolveSearchOnlyDirectory(t *testing.T) {
	t.Parallel()
	// Arrange a directory whose owner can search it but cannot enumerate its entries.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dir := filepath.Join(root, "SearchOnly")
	require.NoError(t, os.Mkdir(dir, 0o100))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) })

	// Act by resolving the directory through a symlink.
	alias := filepath.Join(root, "alias")
	require.NoError(t, os.Symlink(dir, alias))
	physical, err := New(hostfile.New()).ResolveWorkingDirectory(alias)

	// Assert the physical spelling can be read without opening the directory for enumeration.
	require.NoError(t, err)
	require.Equal(t, dir, physical)

	// Act by browsing the same link as an unprivileged user.
	if os.Geteuid() != 0 {
		_, err = New(hostfile.New()).ListDirectories(t.Context(), alias, false)
		// Assert enumeration retains the permission failure and path classification.
		require.ErrorIs(t, err, os.ErrPermission)
		require.ErrorIs(t, err, workbench.ErrInvalidDirectory)
	}
}

// TestResolveGitCommonDir verifies repository discovery across main checkouts, worktrees, symlinks, and errors.
func TestResolveGitCommonDir(t *testing.T) {
	t.Parallel()
	// Arrange a Git repository with a linked worktree, a symlink, a non-Git directory, and a broken .git file.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	mainDir := filepath.Join(root, "main")
	worktreeDir := filepath.Join(root, "linked")
	outsideDir := filepath.Join(root, "outside")
	brokenDir := filepath.Join(root, "broken")
	require.NoError(t, os.MkdirAll(mainDir, 0o700))
	require.NoError(t, os.MkdirAll(outsideDir, 0o700))
	require.NoError(t, os.MkdirAll(brokenDir, 0o700))
	runGit(t, mainDir, "init")
	runGit(t, mainDir, "config", "user.email", "test@example.com")
	runGit(t, mainDir, "config", "user.name", "Test")
	runGit(t, mainDir, "commit", "--allow-empty", "-m", "initial")
	runGit(t, mainDir, "worktree", "add", "-b", "linked", worktreeDir)
	symlinkDir := filepath.Join(root, "worktree-link")
	require.NoError(t, os.Symlink(worktreeDir, symlinkDir))
	require.NoError(t, os.WriteFile(filepath.Join(brokenDir, ".git"), []byte("gitdir: /nonexistent-gitdir\n"), 0o600))
	svc := New(hostfile.New())

	// Act by resolving each directory kind.
	mainCommon, err := svc.ResolveGitCommonDir(t.Context(), mainDir)
	require.NoError(t, err)
	worktreeCommon, err := svc.ResolveGitCommonDir(t.Context(), worktreeDir)
	require.NoError(t, err)
	symlinkCommon, err := svc.ResolveGitCommonDir(t.Context(), symlinkDir)
	require.NoError(t, err)
	outsideCommon, err := svc.ResolveGitCommonDir(t.Context(), outsideDir)
	require.NoError(t, err)
	brokenCommon, brokenErr := svc.ResolveGitCommonDir(t.Context(), brokenDir)

	// Assert checkouts share the physical common dir, non-Git returns None, and broken .git errors.
	expectedCommon := filepath.Join(mainDir, ".git")
	require.Equal(t, mo.Some(expectedCommon), mainCommon)
	require.Equal(t, mainCommon, worktreeCommon)
	require.Equal(t, mainCommon, symlinkCommon)
	require.True(t, outsideCommon.IsNone())
	require.True(t, brokenCommon.IsNone())
	require.Error(t, brokenErr)
	require.ErrorContains(t, brokenErr, "discover Git common directory")
}

// TestResolveGitCommonDirProtected refuses the metadata path reported by Git.
func TestResolveGitCommonDirProtected(t *testing.T) {
	t.Parallel()
	// Arrange a repository whose marker follows a link to synthetic Git metadata.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	checkout := filepath.Join(root, "checkout")
	blocked := filepath.Join(root, "denied-picker-metadata")
	require.NoError(t, os.Mkdir(checkout, 0o700))
	runGit(t, checkout, "init")
	marker := filepath.Join(checkout, ".git")
	require.NoError(t, os.Rename(marker, blocked))
	require.NoError(t, os.Symlink(blocked, marker))
	service := New(hostfile.New(func(path string) bool { return path == blocked }))

	// Act on the checkout while its metadata remains usable by the Git subprocess.
	common, err := service.ResolveGitCommonDir(t.Context(), checkout)

	// Assert the Go resolver refuses the synthetic root instead of publishing its identity.
	require.True(t, common.IsNone())
	require.True(t, hostfile.IsProtected(err), "%v", err)
}

// runGit executes a git command in dir and fails the test with its combined output on error.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), gitBinary, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
}

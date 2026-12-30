//go:build integration

package gitops

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/domain/gitops"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestBlameWorkingSnapshot retains the origin of unchanged lines and marks staged and unstaged edits local.
func TestBlameWorkingSnapshot(t *testing.T) {
	t.Parallel()
	// Arrange committed, staged and unstaged lines alongside a newly staged file.
	s, root := adapter(t), repo(t, true)
	tip := fixtureGit(t, root, "rev-parse", "HEAD")
	put(t, root, "app", "original\nstaged\n")
	fixtureGit(t, root, "add", "app")
	put(t, root, "new", "newly staged\n")
	fixtureGit(t, root, "add", "new")
	const content = "original\nstaged\nunstaged\n"
	put(t, root, "app", content)
	// Act on both index members.
	status, err := s.CheckBlameAvailability(t.Context(), filepath.Join(root, "app"))
	require.NoError(t, err)
	result, err := s.BlameFile(t.Context(), filepath.Join(root, "app"), []byte(content))
	require.NoError(t, err)
	added, err := s.BlameFile(t.Context(), filepath.Join(root, "new"), []byte("newly staged\n"))
	// Assert the committed origin is not replaced by a staged or working-tree snapshot.
	require.NoError(t, err)
	require.Equal(t, webfile.BlameAvailability{
		Status:  webfile.BlameAvailable,
		HeadOID: mo.Some(tip),
	}, status)
	require.Equal(t, []webfile.BlameBlock{
		{StartLine: 1, EndLine: 1, CommitOID: mo.Some(tip)},
		{StartLine: 2, EndLine: 3, CommitOID: mo.None[string]()},
	}, result.Blocks)
	require.Empty(t, added.Commits)
	require.Equal(t, []webfile.BlameBlock{{StartLine: 1, EndLine: 1, CommitOID: mo.None[string]()}}, added.Blocks)
}

// TestBlameEligibility distinguishes exactly tracked paths, protected metadata, and broken histories.
func TestBlameEligibility(t *testing.T) {
	t.Parallel()
	// Arrange a normal checkout, one without its first commit, and one with an invalid commit target.
	s, root, unborn, corrupt := adapter(t), repo(t, true), repo(t, false), repo(t, true)
	put(t, unborn, "staged", "source\n")
	fixtureGit(t, unborn, "add", "staged")
	put(t, corrupt, ".git/refs/heads/main", strings.Repeat("a", 40)+"\n")
	put(t, root, "dir/child", "tracked\n")
	fixtureGit(t, root, "add", "dir/child")
	require.NoError(t, os.RemoveAll(filepath.Join(root, "dir")))
	put(t, root, "dir", "replacement\n")
	outside := t.TempDir()
	put(t, outside, "plain", "plain\n")
	put(t, root, "empty", "")
	fixtureGit(t, root, "add", "empty")
	denied := adapter(t, hostfile.PathDenier(func(path string) bool { return path == filepath.Join(root, ".git") }))
	// Check eligibility independently of whether a path shares a tracked directory prefix.
	for _, tc := range []struct {
		adapter *Service
		path    string
		want    webfile.BlameStatus
	}{
		{s, filepath.Join(outside, "plain"), webfile.BlameNotInRepository},
		{s, filepath.Join(root, ".git", "HEAD"), webfile.BlameNotInRepository},
		{denied, filepath.Join(root, "app"), webfile.BlameNotInRepository},
		{s, filepath.Join(unborn, "staged"), webfile.BlameNoCommits},
		{s, filepath.Join(root, "dir"), webfile.BlameUntracked},
		{s, filepath.Join(root, "empty"), webfile.BlameAvailable},
	} {
		// Act on the fixture path.
		status, err := tc.adapter.CheckBlameAvailability(t.Context(), tc.path)
		// Assert its semantic eligibility.
		require.NoError(t, err, "%s", tc.path)
		require.Equal(t, tc.want, status.Status, "%s", tc.path)
	}
	// Arrange the original Git diagnostic for the damaged branch.
	_, gitErr := gitCommand(
		t.Context(),
		corrupt,
		read,
		"rev-parse",
		"--verify",
		"--end-of-options",
		"HEAD^{commit}",
	).Output()
	var exitErr *exec.ExitError
	require.ErrorAs(t, gitErr, &exitErr)
	diagnostic := strings.TrimSpace(string(exitErr.Stderr))
	require.NotEmpty(t, diagnostic)

	// Act on the damaged branch through availability.
	_, err := s.CheckBlameAvailability(t.Context(), filepath.Join(corrupt, "app"))
	// Assert a classified failure retains Git's diagnostic rather than reporting no commits.
	require.ErrorIs(t, err, webfile.ErrBlameCommandFailed)
	require.ErrorContains(t, err, diagnostic)

	// Act on the same branch through history discovery.
	_, historyErr := s.RecentCommits(t.Context(), corrupt, 1)
	// Assert history also retains Git's diagnostic.
	require.ErrorContains(t, historyErr, diagnostic)

	// Act by blaming the tracked empty snapshot.
	emptyPath := filepath.Join(root, "empty")
	result, err := s.BlameFile(t.Context(), emptyPath, nil)
	// Assert eligible empty content yields no attribution.
	require.NoError(t, err)
	require.Empty(t, result)

	// Act by removing the empty file from the index and blaming it again.
	fixtureGit(t, root, "rm", "--cached", "empty")
	_, err = s.BlameFile(t.Context(), emptyPath, nil)
	// Assert empty content still requires a tracked path.
	require.ErrorIs(t, err, webfile.BlameUntracked.UnavailableError())
}

// TestBlameMergeConflict preserves native Git attribution for committed sides and uncommitted markers.
func TestBlameMergeConflict(t *testing.T) {
	t.Parallel()
	// Arrange a conflicting merge with differing lines committed on each side.
	s, root := adapter(t), repo(t, true)
	fixtureGit(t, root, "switch", "-c", "incoming")
	put(t, root, "app", "incoming\n")
	fixtureGit(t, root, "commit", "-am", "Incoming change")
	incoming := fixtureGit(t, root, "rev-parse", "HEAD")
	fixtureGit(t, root, "switch", "main")
	put(t, root, "app", "current\n")
	fixtureGit(t, root, "commit", "-am", "Current change")
	current := fixtureGit(t, root, "rev-parse", "HEAD")
	cmd := exec.CommandContext(t.Context(), "git", "-C", root, "-c", "merge.conflictStyle=merge",
		"-c", "user.name=Subfleet", "-c", "user.email=test@example.invalid", "merge", "incoming")
	cmd.Env = gitEnv(cmd.Environ(), write)
	output, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(output), "CONFLICT")
	path := filepath.Join(root, "app")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	// Act on the unmerged index entries and visible conflict rows.
	result, err := s.BlameFile(t.Context(), path, content)
	// Assert markers have no commit and both real sides keep their own origin.
	require.NoError(t, err)
	require.Equal(t, []webfile.BlameBlock{
		{StartLine: 1, EndLine: 1, CommitOID: mo.None[string]()},
		{StartLine: 2, EndLine: 2, CommitOID: mo.Some(current)},
		{StartLine: 3, EndLine: 3, CommitOID: mo.None[string]()},
		{StartLine: 4, EndLine: 4, CommitOID: mo.Some(incoming)},
		{StartLine: 5, EndLine: 5, CommitOID: mo.None[string]()},
	}, result.Blocks)
}

// TestBlameHistoricalPathInSubmodule discovers the physical checkout and decodes an escaped rename.
func TestBlameHistoricalPathInSubmodule(t *testing.T) {
	t.Parallel()
	// Arrange a nested Git submodule whose tracked file has been renamed from a quoted Unicode path.
	s, root, donor := adapter(t), repo(t, true), repo(t, false)
	const oldPath, newPath, source = "café\tnote.txt", "renamed.txt", "notes\n"
	put(t, donor, oldPath, source)
	fixtureGit(t, donor, "add", "--", oldPath)
	fixtureGit(t, donor, "commit", "-qm", "Initial notes")
	origin := fixtureGit(t, donor, "rev-parse", "HEAD")
	fixtureGit(t, donor, "mv", oldPath, newPath)
	fixtureGit(t, donor, "commit", "-qm", "Rename notes")
	fixtureGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", donor, "nested")
	alias := filepath.Join(root, "alias.txt")
	require.NoError(t, os.Symlink(filepath.Join("nested", newPath), alias))
	// Act on the physical file admitted by hostfile through the symlink alias.
	opened, err := s.files.Open(t.Context(), alias)
	require.NoError(t, err)
	require.NoError(t, opened.Content.Close())
	result, err := s.BlameFile(t.Context(), opened.Path, []byte(source))
	// Assert the parent checkout is not substituted for the submodule, and the original path is decoded.
	require.NoError(t, err)
	require.Len(t, result.Commits, 1)
	require.Equal(t, origin, result.Commits[0].OID)
	require.Equal(t, mo.Some(oldPath), result.Commits[0].PreviousPath)
}

// TestBlameCleanFilter distinguishes changed source echoes from Git failure and retains stderr.
func TestBlameCleanFilter(t *testing.T) {
	t.Parallel()
	// Arrange a tracked source with a rewriting clean filter.
	s, root := adapter(t), repo(t, true)
	put(t, root, ".gitattributes", "app filter=custom\n")
	fixtureGit(t, root, "config", "filter.custom.clean", "tr a-z A-Z")
	path := filepath.Join(root, "app")
	// Act on the current text before Git conversion.
	result, err := s.BlameFile(t.Context(), path, []byte("original\n"))
	// Assert the transformed lines cannot be used against the displayed snapshot.
	require.ErrorIs(t, err, webfile.ErrBlameIncompatibleContent)
	require.Empty(t, result)

	// Arrange a required filter that fails and produces a substantial stderr diagnostic.
	fixtureGit(t, root, "config", "filter.custom.clean", "seq 1 40000 >&2; exit 1")
	fixtureGit(t, root, "config", "filter.custom.required", "true")
	// Act on the same inspected content.
	result, err = s.BlameFile(t.Context(), path, []byte("original\n"))
	// Assert the failed process explains missing output and its stderr is retained through the final line.
	require.Empty(t, result)
	require.ErrorIs(t, err, webfile.ErrBlameCommandFailed)
	require.NotErrorIs(t, err, webfile.ErrBlameIncompatibleContent)
	var diagnostic *gitops.CommandError
	require.ErrorAs(t, err, &diagnostic)
	require.True(t, strings.HasPrefix(diagnostic.Stderr, "1\n2\n3\n"))
	require.Contains(t, diagnostic.Stderr, "39999\n40000\n")
}

// TestBlameCancellationReapsFilter closes inherited pipes even while a Git helper is blocked.
func TestBlameCancellationReapsFilter(t *testing.T) {
	t.Parallel()
	// Arrange a filter that holds a FIFO open after announcing readiness and never produces stdout.
	s, root := adapter(t), repo(t, true)
	fifo := filepath.Join(root, "ready")
	require.NoError(t, unix.Mkfifo(fifo, 0o600))
	keeper, err := os.OpenFile(fifo, os.O_RDWR|unix.O_NONBLOCK, 0)
	require.NoError(t, err)
	defer func() { _ = keeper.Close() }()
	listener, err := os.OpenFile(fifo, os.O_RDONLY|unix.O_NONBLOCK, 0)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	put(t, root, ".gitattributes", "app filter=stall\n")
	fixtureGit(t, root, "config", "filter.stall.clean", "exec 3>./ready; echo ready >&3; exec sleep 60")
	deadline := time.After(5 * time.Second)
	require.NoError(t, listener.SetReadDeadline(time.Now().Add(5*time.Second)))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.BlameFile(ctx, filepath.Join(root, "app"), []byte("original\n"))
		done <- err
	}()
	pipe := bufio.NewReader(listener)
	ready, err := pipe.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "ready\n", ready)
	require.NoError(t, keeper.Close())
	// Act only once the filter owns the FIFO's write end.
	cancel()
	// Assert request cancellation and closure of the helper's inherited descriptor.
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-deadline:
		t.Fatal("canceled blame did not return")
	}
	_, err = pipe.ReadByte()
	require.ErrorIs(t, err, io.EOF)
}

// TestBlameAvailabilityWithoutGit skips Git entirely without a repository marker.
func TestBlameAvailabilityWithoutGit(t *testing.T) {
	// Arrange a tracked path and probe the filesystem root directly for a marker-free directory.
	s, root := adapter(t), repo(t, true)
	outside := string(filepath.Separator)
	if _, err := os.Lstat(filepath.Join(outside, ".git")); !os.IsNotExist(err) {
		t.Skip("filesystem root does not supply a marker-free directory")
	}
	t.Setenv("PATH", t.TempDir())
	// Act on both paths with the same missing Git executable.
	plain, err := s.CheckBlameAvailability(t.Context(), filepath.Join(outside, "plain"))
	require.NoError(t, err)
	tracked, err := s.CheckBlameAvailability(t.Context(), filepath.Join(root, "app"))
	// Assert the status only requires Git when there is a checkout to inspect.
	require.NoError(t, err)
	require.Equal(t, webfile.BlameNotInRepository, plain.Status)
	require.Equal(t, webfile.BlameGitUnavailable, tracked.Status)
}

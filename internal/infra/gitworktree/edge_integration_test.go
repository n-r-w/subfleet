//go:build integration

package gitworktree

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestGitCommandIsolation verifies inherited Git variables are ignored and complete stderr is retained.
func TestGitCommandIsolation(t *testing.T) {
	// Arrange an unrelated Git directory in the process environment and a noisy checkout hook.
	root, unrelated := repo(t), repo(t)
	t.Setenv("GIT_DIR", filepath.Join(unrelated, ".git"))
	t.Setenv("GIT_WORK_TREE", unrelated)
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("LC_ALL", "POSIX")
	t.Setenv("SUBFLEET_BRANCH", "stale-branch")
	const hook = `#!/bin/sh
[ "$GIT_OPTIONAL_LOCKS" = 0 ] || exit 3
[ "$GIT_TERMINAL_PROMPT" = 0 ] || exit 4
[ "$LC_ALL" = C ] || exit 5
printf 'diagnostic-start\n' >&2
head -c 70000 /dev/zero | tr '\000' x >&2
printf '\ndiagnostic-end\n' >&2
exit 1`
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "hooks", "post-checkout"), []byte(hook), 0o700))
	s := New(hostfile.New(), 0)

	// Act from the selected checkout despite the conflicting inherited Git variables.
	main, err := s.ResolveMainCheckout(t.Context(), root)
	require.NoError(t, err)
	addErr := s.AddWorktree(t.Context(), wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: filepath.Join(t.TempDir(), "linked"),
		Branch:     "topic",
		BaseRef:    fixtureGit(t, root, "rev-parse", "HEAD"),
		Mode:       wsuc.AddNewBranch,
	})
	// Assert the selected repo wins and the exact middle of a long diagnostic is still present.
	require.Equal(t, root, main.RootPath)
	require.ErrorContains(t, addErr, "diagnostic-start\n"+strings.Repeat("x", 70000)+"\ndiagnostic-end\n")

	// Act on a setup script with the same stale Git and Subfleet environment.
	const script = `test -z "${GIT_DIR+x}${GIT_WORK_TREE+x}${GIT_OPTIONAL_LOCKS+x}" &&
 test "$SUBFLEET_BRANCH" = topic`
	err = s.RunSetupScript(t.Context(), wsuc.SetupScriptParams{
		Script:       script,
		RootPath:     root,
		WorktreePath: root,
		Branch:       "topic",
		ProjectName:  "fixture",
		Output:       io.Discard,
	})
	// Assert the child received only freshly supplied worktree context.
	require.NoError(t, err)

	// Arrange a recording Git executable and act on missing and ordinary checkout paths.
	bin := t.TempDir()
	marker := filepath.Join(bin, "invoked")
	t.Setenv("PATH", bin)
	t.Setenv("FIXTURE_INVOKED", marker)
	const recordingGit = "#!/bin/sh\n: > \"$FIXTURE_INVOKED\"\nexit 1\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(recordingGit), 0o700))
	miss, err := s.InspectCheckout(t.Context(), filepath.Join(root, "gone"))
	require.NoError(t, err)
	mainInfo, err := s.InspectCheckout(t.Context(), root)
	// Assert missing paths and ordinary HEAD inspection do not spawn Git.
	require.NoError(t, err)
	require.True(t, miss.MissingOnDisk)
	require.Equal(t, "main", mainInfo.Branch.OrEmpty())
	require.NoFileExists(t, marker)
}

// TestCheckoutErrors distinguishes non-Git directories, broken markers and bare-worktree associations.
func TestCheckoutErrors(t *testing.T) {
	t.Parallel()
	// Arrange a plain folder, a broken Git file and a linked worktree of a bare repo.
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	require.NoError(t, os.Mkdir(plain, 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o700))
	broken := filepath.Join(dir, "broken")
	require.NoError(t, os.Mkdir(broken, 0o700))
	put(t, broken, ".git", "gitdir: nonexistent\n")
	bare := remoteFixture(t, repo(t))
	linked := filepath.Join(dir, "bare-linked")
	fixtureGit(t, bare, "worktree", "add", "-qb", "topic", linked)
	s := New(hostfile.New(), 0)

	// Act on each path.
	plainInfo, err := s.InspectCheckout(t.Context(), plain)
	require.NoError(t, err)
	_, notGit := s.ResolveMainCheckout(t.Context(), plain)
	_, badMarker := s.InspectCheckout(t.Context(), broken)
	_, badDirectory := s.InspectCheckout(t.Context(), filepath.Join(broken, ".git"))
	_, bareLinked := s.ResolveMainCheckout(t.Context(), linked)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, canceled := s.InspectCheckout(ctx, plain)
	// Assert no broken or bare layout impersonates a registered main checkout.
	require.Empty(t, plainInfo.Root)
	require.ErrorIs(t, notGit, workspace.ErrNotGitProject)
	require.Error(t, badMarker)
	require.Error(t, badDirectory)
	require.ErrorIs(t, bareLinked, workspace.ErrBareRepositoryUnsupported)
	require.ErrorIs(t, canceled, context.Canceled)
}

// TestCheckoutFallbacks verifies symlink marker resolution and Git fallback for reftable HEAD.
func TestCheckoutFallbacks(t *testing.T) {
	t.Parallel()
	// Arrange a symlink .git and a detached reftable checkout.
	root := repo(t)
	metadata := filepath.Join(root, "metadata")
	require.NoError(t, os.Rename(filepath.Join(root, ".git"), metadata))
	require.NoError(t, os.Symlink(metadata, filepath.Join(root, ".git")))
	reftable := repo(t, "--ref-format=reftable")
	fixtureGit(t, reftable, "checkout", "--quiet", "--detach")
	s := New(hostfile.New(), 0)

	// Act through both the aliased marker and the reftable checkout.
	alias, err := s.InspectCheckout(t.Context(), root)
	require.NoError(t, err)
	detached, err := s.InspectCheckout(t.Context(), reftable)
	// Assert canonical metadata and correct HEAD facts.
	require.NoError(t, err)
	require.Equal(t, metadata, alias.GitCommonDir.OrEmpty())
	require.Equal(t, "main", alias.Branch.OrEmpty())
	require.True(t, detached.Detached)
	require.Equal(t, fixtureGit(t, reftable, "rev-parse", "HEAD"), detached.HeadOID.OrEmpty())
}

// TestSetupFailure distinguishes setup failure, timeout, and cancellation while preserving diagnostics.
func TestSetupFailure(t *testing.T) {
	t.Parallel()
	// Arrange a setup operation that fails after producing output.
	dir := t.TempDir()
	s := New(hostfile.New(), 0)
	var output bytes.Buffer
	params := wsuc.SetupScriptParams{
		Script:       "printf 'failure detail' >&2; exit 2",
		RootPath:     dir,
		WorktreePath: dir,
		Branch:       "topic",
		ProjectName:  "example",
		Output:       &output,
	}
	// Act on the failing script.
	err := s.RunSetupScript(t.Context(), params)
	// Assert the combined output preserves the shell diagnostic.
	require.Error(t, err)
	require.Equal(t, "failure detail", output.String())

	// Act on a waiting process with a short timeout and a canceled caller before startup.
	short := New(hostfile.New(), 100*time.Millisecond)
	params.Script = "sleep 300"
	params.Output = io.Discard
	timedOut := short.RunSetupScript(t.Context(), params)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	preCanceled := s.RunSetupScript(ctx, params)
	// Assert both termination reasons are distinguishable.
	require.ErrorIs(t, timedOut, context.DeadlineExceeded)
	require.ErrorIs(t, preCanceled, context.Canceled)
}

// TestStatusRequiresKnownCheckout rejects an unlisted or unavailable checkout without claiming it is clean.
func TestStatusRequiresKnownCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a known checkout, an unrelated Git checkout, and a symlink.
	root, unrelated := repo(t), repo(t)
	dir := t.TempDir()
	alias := filepath.Join(dir, "alias")
	require.NoError(t, os.Symlink(root, alias))
	s := New(hostfile.New(), 0)
	inspect := func(path string) error {
		_, err := s.InspectWorktreeStatus(t.Context(), wsuc.StatusParams{
			DisplayOnly:  false,
			KnownLocked:  mo.None[bool](),
			RepoRoot:     root,
			WorktreePath: path,
			BaseRef:      mo.None[string](),
		})
		return err
	}

	// Act against mismatched or unavailable directory identities.
	unlisted := inspect(unrelated)
	aliased := inspect(alias)
	missing := inspect(filepath.Join(dir, "missing"))
	plain := inspect(dir)
	_, missingInventory := s.InspectWorktreeStatus(t.Context(), wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     filepath.Join(dir, "missing-repo"),
		WorktreePath: root,
		BaseRef:      mo.None[string](),
	})
	// Assert each has an error instead of a zero-valued cleanliness result.
	require.ErrorIs(t, unlisted, workspace.ErrWorktreeNotFound)
	require.ErrorIs(t, aliased, workspace.ErrWorktreeStatusRestricted)
	require.ErrorIs(t, missing, os.ErrNotExist)
	require.Error(t, plain)
	require.Error(t, missingInventory)
}

// TestRefFailureBoundaries preserves unsuccessful Git commands and rejects a deletion without a CAS value.
func TestRefFailureBoundaries(t *testing.T) {
	t.Parallel()
	// Arrange a valid branch alongside a missing repository path.
	root := repo(t)
	missing := filepath.Join(root, "missing")
	fixtureGit(t, root, "branch", "keep")
	s := New(hostfile.New(), 0)

	// Act on invalid inspection and mutation targets.
	_, listErr := s.ListRefs(t.Context(), missing)
	_, inventoryErr := s.ListLinkedWorktrees(t.Context(), missing)
	_, availabilityErr := s.BranchAvailability(t.Context(), missing, "keep")
	deleteErr := s.DeleteBranchCAS(t.Context(), root, "keep", "")
	checkErr := s.CheckRefFormat(t.Context(), "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, canceled := s.BranchAvailability(ctx, filepath.Join(root, ".git"), "keep")
	// Assert no command failure becomes an absent branch and no unguarded deletion occurs.
	require.Error(t, listErr)
	require.Error(t, inventoryErr)
	require.Error(t, availabilityErr)
	require.Error(t, deleteErr)
	require.Error(t, checkErr)
	require.ErrorIs(t, canceled, context.Canceled)
	require.Equal(t, "keep", strings.TrimSpace(fixtureGit(t, root, "branch", "--list", "keep")))
}

// TestRecordedMergeTarget verifies an explicit, distinct base ref can authorize deletion without a default.
func TestRecordedMergeTarget(t *testing.T) {
	t.Parallel()
	// Arrange a repo with no authoritative default and a feature at the same commit as its base.
	root := repo(t)
	fixtureGit(t, root, "branch", "-m", "trunk")
	fixtureGit(t, root, "checkout", "-qb", "feature")
	s := New(hostfile.New(), 0)
	ctx := t.Context()
	cases := []struct {
		base     string
		eligible bool
	}{
		{base: "trunk", eligible: true},
		{base: "HEAD", eligible: false},
		{base: "missing", eligible: false},
		{base: fixtureGit(t, root, "rev-parse", "HEAD"), eligible: false},
	}
	for _, tc := range cases {
		// Act with a distinct ref, a symbolic self-reference, a missing ref, or a raw OID.
		status, err := s.InspectWorktreeStatus(ctx, wsuc.StatusParams{
			DisplayOnly:  false,
			KnownLocked:  mo.None[bool](),
			RepoRoot:     root,
			WorktreePath: root,
			BaseRef:      mo.Some(tc.base),
		})
		// Assert only the distinct ref is valid merge and branch deletion evidence.
		require.NoError(t, err)
		require.Equal(t, tc.eligible, status.Merged, "base %s", tc.base)
		require.Equal(t, tc.eligible, status.CanDeleteBranch, "base %s", tc.base)
	}
}

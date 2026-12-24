//go:build !integration

package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// branchFixture supplies a local or remote-tracking ref as discovered by Git.
func branchFixture(branch string, remote mo.Option[string]) workspace.GitRef {
	full, local := "refs/heads/"+branch, branch
	if name, ok := remote.Get(); ok {
		full, local = "refs/remotes/"+branch, strings.TrimPrefix(branch, name+"/")
	}
	return workspace.GitRef{
		Ref:         full,
		LocalBranch: local,
		OID:         "oid",
		Name:        branch,
		Remote:      remote,
		Upstream:    mo.None[string](),
		Behind:      mo.None[int](),
		Ahead:       mo.None[int](),
		CommittedAt: time.Time{},
	}
}

// TestDirectBranchChecksOccupancyBeforeLocalConflict exercises visible branch recovery choices.
func TestDirectBranchChecksOccupancyBeforeLocalConflict(t *testing.T) {
	t.Parallel()
	// Arrange local and remote choices with the same short name, plus a registered occupant.
	local := branchFixture("topic", mo.None[string]())
	remote := branchFixture("origin/topic", mo.Some("origin"))
	refs := RawGitRefs{
		Remotes:       []string{"origin"},
		DefaultRemote: mo.Some("origin"),
		DefaultBranch: mo.Some("main"),
		DefaultRef:    mo.Some("refs/remotes/origin/main"),
		PickerDefault: mo.None[string](),
		Local:         []workspace.GitRef{local},
		Remote:        []workspace.GitRef{remote},
		Worktrees: []workspace.LinkedWorktreeEntry{
			{
				Path: "/linked", HeadOID: mo.Some("oid"), Branch: mo.Some("topic"), Detached: false, Bare: false,
				Prunable: false, Locked: false, IsMain: false,
			},
		},
	}
	selected, err := selectRef(refs, "refs/remotes/origin/topic")
	require.NoError(t, err)
	require.Equal(t, remote, selected)

	// Act and assert both local and remote checkouts report occupation first.
	classified := classifyRefs(refs, nil)
	for _, choice := range []workspace.GitRef{local, remote} {
		_, _, err := directBranch(classified, choice)
		var occupied *workspace.BranchOccupiedError
		require.ErrorAs(t, err, &occupied)
		require.ErrorIs(t, err, workspace.ErrBranchAlreadyCheckedOut)
		require.ErrorContains(t, err, "/linked")
		require.Equal(t, "/linked", occupied.Occupancy.Path)
	}

	// Arrange no occupant, leaving the same-name local branch.
	refs.Worktrees = nil
	classified = classifyRefs(refs, nil)
	// Act and assert the remote cannot silently fall back to the local choice.
	_, _, err = directBranch(classified, remote)
	require.ErrorIs(t, err, workspace.ErrLocalBranchExists)
	branch, mode, err := directBranch(classified, local)
	require.NoError(t, err)
	require.Equal(t, "topic", branch)
	require.Equal(t, AddLocalBranch, mode)

	// Arrange a remote-only choice, then assert selection creates a tracking checkout.
	refs.Local = nil
	classified = classifyRefs(refs, nil)
	branch, mode, err = directBranch(classified, remote)
	require.NoError(t, err)
	require.Equal(t, "topic", branch)
	require.Equal(t, AddRemoteBranch, mode)
}

// TestVerifyDeleteConsent requires exact live branch identity and authoritative eligibility.
func TestVerifyDeleteConsent(t *testing.T) {
	t.Parallel()
	// Arrange an operator-approved branch tip and a clean, distinct-merge preview.
	r := RemoveRequest{
		ProjectKey:              "project",
		WorktreeID:              "worktree",
		ForceDiscardUncommitted: false,
		DeleteBranchName:        "topic",
		ExpectedBranchOID:       "reviewed",
	}
	status := workspace.WorktreeGitStatus{
		Branch:                      mo.Some("topic"),
		Detached:                    false,
		HeadOID:                     mo.Some("reviewed"),
		ModifiedCount:               0,
		UntrackedCount:              0,
		DirtySubmodules:             false,
		IgnoredPresent:              false,
		UnpushedCount:               mo.None[int](),
		DetachedUnreferencedCommits: false,
		Locked:                      false,
		Merged:                      true,
		CanDeleteBranch:             true,
	}

	// Act and assert deletion is permitted only with unchanged live evidence.
	require.NoError(t, verifyDeleteConsent(r, status))
	advanced := status
	advanced.HeadOID = mo.Some("new")
	require.ErrorIs(t, verifyDeleteConsent(r, advanced), workspace.ErrWorktreeBranchChanged)

	// Act and assert a now-unmerged or otherwise protected branch cannot be deleted.
	protected := status
	protected.CanDeleteBranch = false
	require.ErrorIs(t, verifyDeleteConsent(r, protected), workspace.ErrWorktreeBranchProtected)
	protected.Merged = false
	require.ErrorIs(t, verifyDeleteConsent(r, protected), workspace.ErrWorktreeBranchUnmerged)
}

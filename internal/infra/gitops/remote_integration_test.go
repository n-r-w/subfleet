//go:build integration

package gitops

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	gituc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// TestPublishedBranchComparison retains the original base and distinguishes unavailable upstream states.
func TestPublishedBranchComparison(t *testing.T) {
	t.Parallel()
	// Arrange an existing remote main, a new branch with outgoing history and unrelated staged content.
	s, root := adapter(t), repo(t, true)
	remote := t.TempDir()
	fixtureGit(t, remote, "init", "--bare", "-q", "-b", "main")
	fixtureGit(t, root, "remote", "add", "origin", remote)
	fixtureGit(t, root, "push", "-qu", "origin", "main")
	fixtureGit(t, root, "switch", "-qc", "feature")
	fixtureGit(t, root, "commit", "-qm", "outgoing", "--allow-empty")
	put(t, root, "staged", "do not send\n")
	fixtureGit(t, root, "add", "staged")
	stagedHash := observe(t, s, root).IndexHash
	params := gituc.PushParams{
		Root:                root,
		Remote:              "origin",
		DestinationBranch:   "feature",
		SetUpstream:         true,
		ForceWithLease:      false,
		ExpectedUpstreamOID: mo.None[string](),
	}
	// Act by publishing and reading the selected checkout against its recorded original base.
	result, err := s.Push(t.Context(), params)
	require.NoError(t, err)
	state, err := s.InspectState(t.Context(), root, mo.None[string](), mo.Some("origin/main"))
	require.NoError(t, err)
	baseOID := fixtureGit(t, root, "rev-parse", "origin/main")
	tipOID := fixtureGit(t, root, "rev-parse", "feature")
	count, err := s.CommitCountBetween(t.Context(), root, baseOID, tipOID)
	// Assert the base is not silently replaced by the upstream, nor are staged files consumed.
	require.NoError(t, err)
	require.True(t, result.SetUpstream)
	require.Equal(t, 1, count)
	require.Equal(t, "origin/main", state.BaseRef.OrEmpty())
	require.Equal(t, "origin/feature", state.Upstream.OrEmpty())
	require.Equal(t, stagedHash, state.IndexHash)
	require.Empty(t, fixtureGit(t, remote, "ls-tree", "--name-only", "refs/heads/feature", "staged"))
	// Act with a stale override and an implicit direct checkout base.
	direct, err := s.InspectState(t.Context(), root, mo.Some("refs/heads/gone"), mo.Some("refs/heads/feature"))
	// Assert comparison uses local main rather than the feature itself or origin/main.
	require.NoError(t, err)
	require.True(t, direct.HistoryError.IsNone())
	require.Equal(t, "refs/heads/main", direct.BaseRef.OrEmpty())
	require.Equal(t, direct.BaseRef, direct.DefaultBaseRef)

	// Act by passing a symbolic ref and a malformed object ID instead of the observed tips.
	_, refErr := s.CommitCountBetween(t.Context(), root, "origin/main", tipOID)
	_, malformedErr := s.CommitCountBetween(t.Context(), root, baseOID, strings.Repeat("z", len(tipOID)))
	// Assert the range counter requires two full object IDs.
	require.ErrorIs(t, refErr, gitops.ErrInvalidRef)
	require.ErrorIs(t, malformedErr, gitops.ErrInvalidRef)

	// Act by losing the remote-tracking ref and then removing its fetch mapping.
	fixtureGit(t, root, "update-ref", "-d", "refs/remotes/origin/feature")
	gone := observe(t, s, root)
	fixtureGit(t, root, "config", "--unset-all", "remote.origin.fetch")
	unknown := observe(t, s, root)
	// Assert stale tracking and unobservable tracking are distinguished.
	require.True(t, gone.UpstreamGone)
	require.False(t, gone.UpstreamUnknown)
	require.True(t, unknown.UpstreamUnknown)
	require.False(t, unknown.UpstreamGone)
	require.Equal(t, "feature", unknown.UpstreamBranch.OrEmpty())
}

// TestPushTransportFailure keeps the previously committed change retryable and preserves staged content.
func TestPushTransportFailure(t *testing.T) {
	t.Parallel()
	// Arrange a failing destination for an ordinary push, not a publication or lease.
	s, root := adapter(t), repo(t, true)
	fixtureGit(t, root, "remote", "add", "origin", t.TempDir()+"/missing.git")
	tip := observe(t, s, root).HeadOID
	put(t, root, "staged", "local\n")
	fixtureGit(t, root, "add", "staged")
	params := gituc.PushParams{
		Root:                root,
		Remote:              "origin",
		DestinationBranch:   "main",
		SetUpstream:         false,
		ForceWithLease:      false,
		ExpectedUpstreamOID: mo.None[string](),
	}
	// Act by attempting to push to the unavailable repository.
	result, err := s.Push(t.Context(), params)
	// Assert preservation of the original transport diagnostic, commit and staged file.
	require.ErrorContains(t, err, "Could not read from remote repository")
	require.Equal(t, gitops.PushErrorTransport, result.ErrorKind.OrEmpty())
	require.Equal(t, tip, observe(t, s, root).HeadOID)
	require.Equal(t, "staged", fixtureGit(t, root, "diff", "--cached", "--name-only"))
}

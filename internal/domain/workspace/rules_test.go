//go:build !integration

package workspace

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestContainsPath distinguishes canonical root and descendants from siblings and invalid paths.
func TestContainsPath(t *testing.T) {
	t.Parallel()
	// Arrange the worktree root and nearby candidates.
	const root = "/checkout/wt-a"
	// Act and assert each candidate against the root.
	require.True(t, ContainsPath(root, root))
	require.True(t, ContainsPath(root, root+"/pkg/deep"))
	require.False(t, ContainsPath(root, root+"-2/pkg"))
	require.False(t, ContainsPath(root, "/checkout"))
	require.False(t, ContainsPath("relative", "relative"))
	require.True(t, ContainsPath("/", root))
}

// TestValidateBranchPrefix covers prefixes that can and cannot form Git branch names.
func TestValidateBranchPrefix(t *testing.T) {
	t.Parallel()
	// Arrange valid namespaces and malformed ref components.
	valid := []string{"wt/", "feature", "feature/test/", "café/", "x.locked/", "x@y/", "a./nested/", "a./"}
	invalid := []string{
		"",
		" ",
		"/foo",
		"a..b",
		"a//b",
		"a.lock/b",
		"a.lock/",
		"a.lock",
		".a/",
		"a/.b",
		"a.",
		"-a/",
		"a b",
		"a\tb",
		"a\x7fb",
		"a\x00b",
		"a~b",
		"a^b",
		"a:b",
		"a?b",
		"a*b",
		"a[b",
		"a\\b",
		"a@{b",
	}
	for _, prefix := range valid {
		// Act and assert acceptance.
		require.NoError(t, ValidateBranchPrefix(prefix), "%q", prefix)
	}
	for _, prefix := range invalid {
		// Act and assert rejection.
		require.Error(t, ValidateBranchPrefix(prefix), "%q", prefix)
	}
}

// TestWorkspaceDirectoryRelations covers strict containment and disjoint canonical paths.
func TestWorkspaceDirectoryRelations(t *testing.T) {
	t.Parallel()
	// Arrange overlapping, disjoint, and non-canonical paths.
	cases := []struct {
		target, root     string
		inside, disjoint bool
	}{
		{"/wt", "/wt", false, false},
		{"/wt/sub", "/wt", true, false},
		{"/wt", "/wt/sub", false, false},
		{"/wt-2", "/wt", false, true},
		{"/wt", "/", true, false},
		{"/", "/", false, false},
		{"/other..dir", "/wt", false, true},
		{"/wt/sub/../escape", "/wt", false, false},
		{"/wt/sub", "/wt/../wt", false, false},
		{"", "/wt", false, false},
		{"/wt", "", false, false},
		{"wt/sub", "/wt", false, false},
		{"/wt/sub", "wt", false, false},
	}
	for _, tc := range cases {
		// Act through both directory invariants.
		inside := IsStrictlyInside(tc.target, tc.root)
		disjoint := DisjointDirectories(tc.target, tc.root)
		// Assert ancestry and symmetric disjointness.
		require.Equal(t, tc.inside, inside, "%q vs %q", tc.target, tc.root)
		require.Equal(t, tc.disjoint, disjoint, "%q vs %q", tc.target, tc.root)
		require.Equal(t, tc.disjoint, DisjointDirectories(tc.root, tc.target))
	}
}

// TestBranchDeletionEligibility checks each independent exclusion.
func TestBranchDeletionEligibility(t *testing.T) {
	t.Parallel()
	// Arrange a branch that is eligible, then vary each condition individually.
	cases := []struct {
		branch, defaultBranch     string
		merged, occupied, allowed bool
	}{
		{"feature", "main", true, false, true},
		{"feature", "", true, false, true},
		{"", "main", true, false, false},
		{"main", "main", true, false, false},
		{"feature", "main", false, false, false},
		{"feature", "main", true, true, false},
	}
	for _, tc := range cases {
		// Act and assert the resulting eligibility.
		require.Equal(t, tc.allowed, CanDeleteBranch(tc.branch, tc.defaultBranch, tc.merged, tc.occupied), "%+v", tc)
	}
}

// TestMatchesMain covers canonical main identity and rejects unavailable or foreign checkouts.
func TestMatchesMain(t *testing.T) {
	t.Parallel()
	// Arrange a detached main checkout and variations of its recorded identity.
	const root, common = "/repo", "/repo/.git"
	for _, tc := range []struct {
		name, liveRoot, recordedRoot, recordedCommon string
		liveCommon                                   mo.Option[string]
		linked, bare, missing, want                  bool
	}{
		{"main", root, root, common, mo.Some(common), false, false, false, true},
		{"clean paths", root + "/.", root + "/", common, mo.Some(common), false, false, false, true},
		{"foreign root", root + "-other", root, common, mo.Some(common), false, false, false, false},
		{"foreign metadata", root, root, common, mo.Some("/other/.git"), false, false, false, false},
		{"absent live metadata", root, root, common, mo.None[string](), false, false, false, false},
		{"absent recorded metadata", root, root, "", mo.Some(""), false, false, false, false},
		{"linked", root, root, common, mo.Some(common), true, false, false, false},
		{"bare", root, root, common, mo.Some(common), false, true, false, false},
		{"missing", root, root, common, mo.Some(common), false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			info := CheckoutInfo{
				Root:          tc.liveRoot,
				GitCommonDir:  tc.liveCommon,
				Branch:        mo.None[string](),
				HeadOID:       mo.None[string](),
				IsLinked:      tc.linked,
				Detached:      true,
				Bare:          tc.bare,
				MissingOnDisk: tc.missing,
			}
			// Act by matching the live checkout to the recorded project.
			got := info.MatchesMain(tc.recordedRoot, tc.recordedCommon)
			// Assert that only the live main identity is admitted.
			require.Equal(t, tc.want, got)
		})
	}
}

// TestProjectIsGit derives Git identity solely from presence of shared metadata.
func TestProjectIsGit(t *testing.T) {
	t.Parallel()
	// Arrange the same project with and without Git metadata.
	project := Project{}
	// Act and assert that an absent option is non-Git.
	require.False(t, project.IsGit())
	// Act and assert that a present option is Git.
	project.GitCommonDir = mo.Some("/repo/.git")
	require.True(t, project.IsGit())
}

// TestInventoryEligibility distinguishes live inspection from branch import.
func TestInventoryEligibility(t *testing.T) {
	t.Parallel()
	// Arrange live and excluded entries under the same scratch policy.
	patterns := []string{"", "/scratch/"}
	for _, tc := range []struct {
		path, branch                                                   string
		main, bare, prunable, detached, allowMain, inspect, importable bool
	}{
		{"/topic", "topic", false, false, false, false, false, true, true},
		{"/main", "main", true, false, false, false, true, true, false},
		{"/main", "main", true, false, false, false, false, false, false},
		{"/bare", "", false, true, false, false, false, false, false},
		{"/gone", "topic", false, false, true, false, false, false, false},
		{"", "topic", false, false, false, false, false, false, false},
		{"/repo/scratch", "topic", false, false, false, false, false, false, false},
		{"/detached", "", false, false, false, true, false, true, false},
		{"/unknown", "", false, false, false, false, false, true, false},
	} {
		entry := LinkedWorktreeEntry{
			Path:     tc.path,
			Branch:   mo.EmptyableToOption(tc.branch),
			HeadOID:  mo.None[string](),
			Detached: tc.detached,
			IsMain:   tc.main,
			Bare:     tc.bare,
			Prunable: tc.prunable,
			Locked:   false,
		}
		// Act on the inventory alone.
		inspect := entry.EligibleForInspection(patterns, tc.allowMain)
		importable := entry.EligibleForImport(patterns)
		// Assert eligibility for each consumer.
		require.Equal(t, tc.inspect, inspect, tc.path)
		require.Equal(t, tc.importable, importable, tc.path)
	}
}

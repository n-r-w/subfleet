//go:build !integration

package workspace

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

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

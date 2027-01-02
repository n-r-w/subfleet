//go:build !integration

package gitops

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// TestParseStatus verifies checkout headers and literal path bytes survive a porcelain observation.
func TestParseStatus(t *testing.T) {
	t.Parallel()
	// Arrange an unborn checkout with independent index and working-tree status.
	path := "subdir/:- name\twith\nwhitespace"
	raw := "# branch.oid (initial)\x00# branch.head topic\x00" +
		"1 MM N... 100644 100644 100644 a b " + path + "\x00? other\x00"
	// Act by parsing the NUL-delimited response.
	status, err := parseStatus(raw)
	// Assert the observation retains both columns and the path exactly.
	require.NoError(t, err)
	require.True(t, status.unborn)
	require.Equal(t, "topic", status.branch.OrEmpty())
	require.Len(t, status.entries, 2)
	require.Equal(t, path, status.entries[0].path)
	require.Equal(t, byte('M'), status.entries[0].x)
	require.Equal(t, byte('M'), status.entries[0].y)
	require.Equal(t, untracked, status.entries[1].kind)
	// Act with an unrepresentable directory alongside valid changes.
	_, err = parseStatus(raw + "? bad\xff/\x00")
	// Assert bulk selection cannot proceed from a partial snapshot.
	require.ErrorIs(t, err, gitops.ErrInvalidPath)
}

// TestNameStatusAndNumstatPairs verifies rename metadata with whitespace and binary markers.
func TestNameStatusAndNumstatPairs(t *testing.T) {
	t.Parallel()
	// Arrange a rename with whitespace in its literal endpoints and Git's binary numstat row.
	old, path := "old name\twith tab", "new name\nwith newline"
	raw := "R100\x00" + old + "\x00" + path + "\x00"
	// Act by decoding both metadata streams for the rename.
	file, _, err := parseNameStatus(raw)
	require.NoError(t, err)
	dest, _, err := statPath("-\t-\t", old+"\x00"+path+"\x00")
	require.NoError(t, err)
	require.NoError(t, applyStat(&file, "-\t-\t"))
	// Assert both streams identify the same destination and no text counts are invented.
	require.Equal(t, path, dest)
	require.Equal(t, path, file.Path)
	require.Equal(t, old, file.OldPath.OrEmpty())
	require.Equal(t, review.Binary, file.Preview)
	require.True(t, file.Added.IsNone())
}

// TestValidGitPaths accepts literal glob and pathspec characters, not administrative or escaping paths.
func TestValidGitPaths(t *testing.T) {
	t.Parallel()
	// Arrange canonical and invalid Git paths.
	accepted := []string{"pkg/a*", ":(glob)x", "-patch", "pkg/two words"}
	rejected := []string{
		"", ".", "/tmp/file", "../file", "pkg/../file", "pkg/.git/config", ".GIT", "dir/", "nul\x00byte",
	}
	// Act and assert each path is accepted or rejected before it becomes a Git argument.
	for _, path := range accepted {
		require.True(t, validPath(path), "%q", path)
	}
	for _, path := range rejected {
		require.False(t, validPath(path), "%q", path)
	}
}

// TestPushFailureKinds distinguishes recovery cases without discarding the underlying error.
func TestPushFailureKinds(t *testing.T) {
	t.Parallel()
	// Arrange porcelain records and original stderr as emitted for common failures.
	cases := []struct {
		status     string
		diagnostic string
		kind       gitops.PushErrorKind
		lease      bool
	}{
		{
			status: "!\tHEAD:refs/heads/main\t[rejected] (stale info)", diagnostic: "failed to push",
			kind: gitops.PushErrorRejected, lease: true,
		},
		{
			status: "!\tHEAD:refs/heads/main\t[rejected] (fetch first)", diagnostic: "failed to push",
			kind: gitops.PushErrorNonFastForward, lease: false,
		},
		{
			status: "!\tHEAD:refs/heads/main\t[remote rejected] (hook declined)", diagnostic: "hook rejected",
			kind: gitops.PushErrorRejected, lease: false,
		},
		{
			status: "", diagnostic: "Could not read from remote repository",
			kind: gitops.PushErrorTransport, lease: false,
		},
		{status: "", diagnostic: "unexpected Git failure", kind: gitops.PushErrorUnknown, lease: false},
	}
	for _, tc := range cases {
		original := errors.New(tc.diagnostic)
		// Act by classifying while preserving the original error.
		kind, err := classifyPush(tc.status, original)
		// Assert recovery classification, including the stale-lease sentinel only on lease failure.
		require.Equal(t, tc.kind, kind.OrEmpty())
		require.ErrorIs(t, err, original)
		require.Equal(t, tc.lease, errors.Is(err, gitops.ErrLeaseRejected))
	}
}

// TestFormatDraftPatchFairlySharesBudget ensures one large file cannot starve smaller file diffs.
func TestFormatDraftPatchFairlySharesBudget(t *testing.T) {
	t.Parallel()
	// Arrange one huge generated file diff followed by two compact human-authored file diffs.
	huge := "diff --git a/api/gen.go b/api/gen.go\n--- a/api/gen.go\n+++ b/api/gen.go\n@@ -1 +1,200 @@\n" +
		strings.Repeat("+generated line content for fair budgeting test\n", 120)
	smallA := "diff --git a/pkg/fix.go b/pkg/fix.go\n--- a/pkg/fix.go\n+++ b/pkg/fix.go\n@@ -1 +1 @@\n+real fix\n"
	smallB := "diff --git a/pkg/utf8.txt b/pkg/utf8.txt\n" +
		"--- a/pkg/utf8.txt\n+++ b/pkg/utf8.txt\n@@ -1 +1 @@\n+привет мир\n"
	combined := huge + smallA + smallB

	// Act by formatting within a tight budget that forces clipping only the oversized file.
	const budget = 1024
	got, cut := formatDraftPatch(combined, budget)

	// Assert smaller files stay intact, the huge file carries an omission marker, and UTF-8 stays valid.
	require.True(t, cut)
	require.LessOrEqual(t, len(got), budget)
	require.True(t, utf8.ValidString(got))
	require.Contains(t, got, smallA)
	require.Contains(t, got, smallB)
	require.Contains(t, got, "...(diff truncated,")

	// Act by formatting when the full patch already fits within budget.
	full, fullCut := formatDraftPatch(smallA+smallB, budget)

	// Assert no truncation occurs when the patch fits.
	require.False(t, fullCut)
	require.Equal(t, smallA+smallB, full)
}

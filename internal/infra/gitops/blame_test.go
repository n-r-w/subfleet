//go:build !integration

package gitops

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestBlamePorcelain merges adjacent attribution, deduplicates commits, and decodes historical paths.
func TestBlamePorcelain(t *testing.T) {
	t.Parallel()
	// Arrange SHA-256 attribution, repeated commit metadata omission, mixed line endings, and an escaped name.
	oid := strings.Repeat("a", 64)
	uncommitted := strings.Repeat("0", 64)
	raw := fmt.Sprintf(
		"%s 1 1 2\nauthor Test Author\nauthor-time 123\nsummary Add rows\nfilename \"old\\tnameé.txt\"\n"+
			"\tfirst\n%s 2 2\n\tsecond\r\n%s 3 3 1\nfilename new.txt\n\tlast\n",
		oid, oid, uncommitted,
	)
	// Act on the verified disk snapshot, including its non-terminated last line.
	result, err := parseBlamePorcelain(strings.NewReader(raw), "new.txt", []byte("first\r\nsecond\r\nlast"),
		func(path string) bool { return path == "old\tnameé.txt" })
	// Assert that commit metadata and inclusive rendered rows represent the same snapshot.
	require.NoError(t, err)
	require.Equal(t, 3, result.LineCount)
	require.Equal(t, []webfile.BlameCommit{{
		OID: oid, ShortOID: "aaaaaaa", Author: "Test Author", AuthoredAt: time.Unix(123, 0).UTC(),
		Subject: "Add rows", PreviousPath: mo.Some("old\tnameé.txt"),
	}}, result.Commits)
	require.Equal(t, []webfile.BlameBlock{
		{StartLine: 1, EndLine: 2, CommitOID: mo.Some(oid)},
		{StartLine: 3, EndLine: 3, CommitOID: mo.None[string]()},
	}, result.Blocks)
}

// TestBlamePorcelainHistoricalPath omits unauthorized or ambiguous historical path hints.
func TestBlamePorcelainHistoricalPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, next string
		allowed    bool
	}{
		{"denied", "", false},
		{"ambiguous", "filename current\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange rows from one commit with the selected path-policy or ambiguity condition.
			oid := strings.Repeat("a", 40)
			raw := fmt.Sprintf("%s 1 1 1\nauthor Alice\nauthor-time 123\nsummary Rename\nfilename old\n\tfirst\n"+
				"%s 2 2 1\n%s\tsecond\n", oid, oid, tc.next)
			// Act by parsing the commit's attributions.
			result, err := parseBlamePorcelain(strings.NewReader(raw), "current", []byte("first\nsecond"),
				func(string) bool { return tc.allowed })
			// Assert the metadata remains deduplicated and the path hint is absent.
			require.NoError(t, err)
			require.Len(t, result.Commits, 1)
			require.True(t, result.Commits[0].PreviousPath.IsNone())
		})
	}
}

// TestBlamePorcelainLargeSource accepts very long rows and high line counts under the source byte limit.
func TestBlamePorcelainLargeSource(t *testing.T) {
	t.Parallel()
	// Arrange a long minified row followed by enough short rows to exceed a raw-stream output cap.
	const shortLines = 600_000
	oid, long := strings.Repeat("0", 40), strings.Repeat("x", 130<<10)
	var raw strings.Builder
	fmt.Fprintf(&raw, "%s 1 1 %d\n\t%s\n", oid, shortLines+1, long)
	for n := 2; n <= shortLines+1; n++ {
		fmt.Fprintf(&raw, "%s %d %d\n\tx\n", oid, n, n)
	}
	source := long + "\n" + strings.Repeat("x\n", shortLines)
	// Act on the full expanded stream.
	result, err := parseBlamePorcelain(strings.NewReader(raw.String()), "app", []byte(source), nil)
	// Assert every row is verified and compacted into one range.
	require.NoError(t, err)
	require.Equal(t, shortLines+1, result.LineCount)
	require.Equal(
		t,
		[]webfile.BlameBlock{{StartLine: 1, EndLine: shortLines + 1, CommitOID: mo.None[string]()}},
		result.Blocks,
	)
}

// TestBlamePorcelainMetadataBudget stops when accumulation exceeds its separate metadata cap.
func TestBlamePorcelainMetadataBudget(t *testing.T) {
	t.Parallel()
	// Arrange a valid row frame followed by excessive individually bounded metadata headers.
	oid := strings.Repeat("0", 40)
	fields := strings.Repeat("extra "+strings.Repeat("a", 32<<10)+"\n", 512)
	// Act before the large metadata can reach an echoed source row.
	_, err := parseBlamePorcelain(strings.NewReader(oid+" 1 1 1\n"+fields+"\tx\n"), "app", []byte("x"), nil)
	// Assert failure comes from the cumulative limit and not source text size.
	require.ErrorContains(t, err, "metadata exceeds")
}

// TestBlamePorcelainRejectsInconsistentStream discards attribution when source or protocol records disagree.
func TestBlamePorcelainRejectsInconsistentStream(t *testing.T) {
	t.Parallel()
	oid := strings.Repeat("0", 40)
	for _, tc := range []struct {
		name, content, raw string
		incompatible       bool
	}{
		{"rewritten", "visible", oid + " 1 1 1\n\trewritten\n", true},
		{"omitted", "first\nsecond", oid + " 1 1 1\n\tfirst\n", true},
		{"extra", "one", oid + " 1 1 2\n\tone\n" + oid + " 2 2\n\ttwo\n", true},
		{"bad row position", "one", oid + " 1 2 1\n\tone\n", false},
		{"oversized header", "one", strings.Repeat("a", 64<<10) + "!\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the selected inconsistent stream.
			reader := strings.NewReader(tc.raw)
			// Act by decoding it against the exact source.
			result, err := parseBlamePorcelain(reader, "app", []byte(tc.content), nil)
			// Assert no partial attribution escapes and content failures remain distinguishable.
			require.Error(t, err)
			require.Empty(t, result)
			if tc.incompatible {
				require.ErrorIs(t, err, webfile.ErrBlameIncompatibleContent)
			} else {
				require.NotErrorIs(t, err, webfile.ErrBlameIncompatibleContent)
			}
		})
	}
}

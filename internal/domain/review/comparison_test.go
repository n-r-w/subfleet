//go:build !integration

package review

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestClassifyTextComparison verifies binary rejection, EOL/BOM-only metadata fallback,
// trailing-newline preservation, and real text diffs across shared comparison rules.
func TestClassifyTextComparison(t *testing.T) {
	t.Parallel()
	// Arrange representative comparison pairs covering text, EOL/BOM-only, trailing newline, mode/rename, and binary.
	noneStr := mo.None[string]()
	noneBytes := mo.None[[]byte]()

	// Act and assert pure LF->CRLF, CR->LF, BOM-only, and BOM+CRLF transitions fall back to metadata with clear notes.
	encodingCases := []struct {
		name     string
		oldBytes []byte
		newBytes []byte
		oldMode  string
		newMode  string
		oldName  string
		newName  string
		wantNote string
	}{
		{
			name:     "lf to crlf only",
			oldBytes: []byte("one\ntwo\n"),
			newBytes: []byte("one\r\ntwo\r\n"),
			oldMode:  "100644",
			newMode:  "100644",
			oldName:  "a.txt",
			newName:  "a.txt",
			wantNote: "Line endings changed",
		},
		{
			name:     "cr to lf only",
			oldBytes: []byte("one\rtwo\r"),
			newBytes: []byte("one\ntwo\n"),
			oldMode:  "100644",
			newMode:  "100644",
			oldName:  "a.txt",
			newName:  "a.txt",
			wantNote: "Line endings changed",
		},
		{
			name:     "utf8 bom added only",
			oldBytes: []byte("one\n"),
			newBytes: []byte("\xef\xbb\xbfone\n"),
			oldMode:  "100644",
			newMode:  "100644",
			oldName:  "a.txt",
			newName:  "a.txt",
			wantNote: "UTF-8 BOM changed",
		},
		{
			name:     "bom and crlf changed with mode",
			oldBytes: []byte("one\n"),
			newBytes: []byte("\xef\xbb\xbfone\r\n"),
			oldMode:  "100644",
			newMode:  "100755",
			oldName:  "old.sh",
			newName:  "new.sh",
			wantNote: "Renamed from old.sh to new.sh; File mode changed (100644 -> 100755); Line endings and UTF-8 BOM changed",
		},
		{
			name:     "byte identical pure rename",
			oldBytes: []byte("same\n"),
			newBytes: []byte("same\n"),
			oldMode:  "100644",
			newMode:  "100644",
			oldName:  "old.txt",
			newName:  "new.txt",
			wantNote: "Renamed from old.txt to new.txt",
		},
	}
	for _, tc := range encodingCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ClassifyTextComparison(TextComparisonInput{
				Layer:      "unstaged",
				OldName:    mo.Some(tc.oldName),
				NewName:    mo.Some(tc.newName),
				OldMode:    tc.oldMode,
				NewMode:    tc.newMode,
				OldContent: mo.Some(tc.oldBytes),
				NewContent: mo.Some(tc.newBytes),
			})
			require.Equal(t, SectionMetadata, got.Kind)
			require.Equal(t, Text, got.Preview)
			require.Equal(t, mo.Some(tc.oldName), got.OldName)
			require.Equal(t, mo.Some(tc.newName), got.NewName)
			require.Equal(t, mo.Some(tc.wantNote), got.MetadataNote)
			require.True(t, got.OldContent.IsNone())
			require.True(t, got.NewContent.IsNone())
			require.True(t, got.PlainPatch.IsNone())
		})
	}

	// Act and assert trailing-newline addition/removal, changed CRLF text, and absent sides remain SectionText.
	textCases := []struct {
		name     string
		oldName  mo.Option[string]
		newName  mo.Option[string]
		oldBytes mo.Option[[]byte]
		newBytes mo.Option[[]byte]
	}{
		{
			name:     "trailing newline added",
			oldName:  mo.Some("a.txt"),
			newName:  mo.Some("a.txt"),
			oldBytes: mo.Some([]byte("hello")),
			newBytes: mo.Some([]byte("hello\n")),
		},
		{
			name:     "trailing crlf removed",
			oldName:  mo.Some("a.txt"),
			newName:  mo.Some("a.txt"),
			oldBytes: mo.Some([]byte("hello\r\n")),
			newBytes: mo.Some([]byte("hello")),
		},
		{
			name:     "text changed with crlf preserved",
			oldName:  mo.Some("a.txt"),
			newName:  mo.Some("a.txt"),
			oldBytes: mo.Some([]byte("one\r\n")),
			newBytes: mo.Some([]byte("two\r\n")),
		},
		{
			name:     "added empty file",
			oldName:  noneStr,
			newName:  mo.Some("empty.txt"),
			oldBytes: noneBytes,
			newBytes: mo.Some([]byte("")),
		},
		{
			name:     "deleted file",
			oldName:  mo.Some("gone.txt"),
			newName:  noneStr,
			oldBytes: mo.Some([]byte("bye\n")),
			newBytes: noneBytes,
		},
	}
	for _, tc := range textCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ClassifyTextComparison(TextComparisonInput{
				Layer:      "unstaged",
				OldName:    tc.oldName,
				NewName:    tc.newName,
				OldMode:    "100644",
				NewMode:    "100644",
				OldContent: tc.oldBytes,
				NewContent: tc.newBytes,
			})
			require.Equal(t, SectionText, got.Kind)
			require.Equal(t, Text, got.Preview)
			require.Equal(t, tc.oldName, got.OldName)
			require.Equal(t, tc.newName, got.NewName)
		})
	}

	// Act and assert NUL bytes and invalid UTF-8 produce SectionUnavailable with default binary diagnostic.
	for _, bad := range [][]byte{[]byte("a\x00b"), {0xff, 0xfe}} {
		got := ClassifyTextComparison(TextComparisonInput{
			Layer:      "staged",
			OldName:    mo.Some("bin"),
			NewName:    mo.Some("bin"),
			OldMode:    "100644",
			NewMode:    "100644",
			OldContent: mo.Some([]byte("ok\n")),
			NewContent: mo.Some(bad),
		})
		require.Equal(t, SectionUnavailable, got.Kind)
		require.Equal(t, Binary, got.Preview)
		require.True(t, got.Diagnostic.IsSome())
	}
}

// TestUnavailableSectionDiagnostics checks default diagnostics and explicit diagnostic preservation.
func TestUnavailableSectionDiagnostics(t *testing.T) {
	t.Parallel()
	// Act across each preview kind without custom diagnostic and with a custom error message.
	for _, kind := range []Preview{Binary, Oversized, Conflict, Submodule, Inaccessible} {
		sec := UnavailableSection("unstaged", kind, "")
		require.Equal(t, SectionUnavailable, sec.Kind)
		require.Equal(t, kind, sec.Preview)
		require.NotEmpty(t, sec.Diagnostic.OrEmpty())
	}
	custom := UnavailableSection("staged", Inaccessible, "permission denied")
	require.Equal(t, mo.Some("permission denied"), custom.Diagnostic)
}

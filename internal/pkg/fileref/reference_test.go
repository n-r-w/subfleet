//go:build !integration

package fileref

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLineRanges resolves the same range in plain text, inline code and Markdown destinations.
func TestLineRanges(t *testing.T) {
	t.Parallel()
	for _, dash := range []string{"-", "–", "—"} {
		for _, locator := range []string{":154" + dash + "175", "#L154" + dash + "L175"} {
			// Arrange a reference embedded in punctuation or Markdown.
			const path = "internal/infra/driver/codex/session/controls.go"
			raw := path + locator
			for _, targets := range [][]Target{
				PlainTargets("See (" + raw + ")."),
				MarkdownTargets("`" + raw + "`"),
				MarkdownTargets("[source](" + raw + ")"),
			} {
				// Act through the same parser used for transcript grants.
				var refs []Ref
				for key, ref := range Resolve(targets, "/repo", "") {
					require.Equal(t, raw, key)
					refs = append(refs, ref)
				}
				// Assert the locator stays in the source token, not the resolved filename.
				require.Len(t, refs, 1, raw)
				require.Equal(t, "/repo/"+path, refs[0].Path)
				require.Equal(t, 154, refs[0].Start.MustGet())
				require.Equal(t, 175, refs[0].End.MustGet())
			}
		}
	}
}

// TestLiteralReferences round-trips inserted references and preserves bare links within command spans.
func TestLiteralReferences(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input, raw, path string
		start, end       int
	}{
		{input: "See docs/c#guide.md#L12.", raw: "docs/c#guide.md#L12", path: "docs/c#guide.md", start: 12, end: 0},
		{input: "[see internal/retry.go#L31].", raw: "internal/retry.go#L31", path: "internal/retry.go", start: 31, end: 0},
		{input: "{internal/retry.go#L31}.", raw: "internal/retry.go#L31", path: "internal/retry.go", start: 31, end: 0},
		{
			input: "([see internal/retry.go#L31].).",
			raw:   "internal/retry.go#L31",
			path:  "internal/retry.go",
			start: 31,
			end:   0,
		},
		{input: "routes/[id]/page.tsx", raw: "routes/[id]/page.tsx", path: "routes/[id]/page.tsx", start: 0, end: 0},
		{input: "scripts/deploy#L10", raw: "scripts/deploy#L10", path: "scripts/deploy", start: 10, end: 0},
		{input: `".env"`, raw: ".env", path: ".env", start: 0, end: 0},
		{input: `"LICENSE#L12"`, raw: "LICENSE#L12", path: "LICENSE", start: 12, end: 0},
		{input: `"#notes.md"`, raw: "#notes.md", path: "#notes.md", start: 0, end: 0},
		{input: `"docs/My Notes.md#L12-L15"`, raw: "docs/My Notes.md#L12-L15", path: "docs/My Notes.md", start: 12, end: 15},
		{input: `"docs/O'Brien.md#L4"`, raw: "docs/O'Brien.md#L4", path: "docs/O'Brien.md", start: 4, end: 0},
		{
			input: `"docs/Release Notes.rstx"`,
			raw:   "docs/Release Notes.rstx",
			path:  "docs/Release Notes.rstx",
			start: 0,
			end:   0,
		},
		{input: "`docs/\"draft\".md#L3`", raw: `docs/"draft".md#L3`, path: `docs/"draft".md`, start: 3, end: 0},
		{input: "`go test ./foo.go`", raw: "./foo.go", path: "foo.go", start: 0, end: 0},
		{input: "`go test ./foo.go`", raw: "go test ./foo.go", path: "go test ./foo.go", start: 0, end: 0},
	} {
		// Arrange the candidate in both transcript forms.
		for _, targets := range [][]Target{PlainTargets(tc.input), MarkdownTargets(tc.input)} {
			// Act by resolving the candidates in encounter order as the grant issuer does.
			refs := maps.Collect(Resolve(targets, "/repo", ""))
			// Assert the literal filename and locator survive extraction.
			require.Contains(t, refs, tc.raw, tc.input)
			ref := refs[tc.raw]
			require.Equal(t, "/repo/"+tc.path, ref.Path, tc.input)
			require.Equal(t, tc.start, ref.Start.OrEmpty(), tc.input)
			require.Equal(t, tc.end, ref.End.OrEmpty(), tc.input)
		}
	}
}

// TestDelimitedReferenceLimits rejects schemes, directories, glob syntax, and multiline plain spans.
func TestDelimitedReferenceLimits(t *testing.T) {
	t.Parallel()
	// Arrange ineligible candidates and an adjacent valid path in a delimited span.
	input := `"https://example.org/a" "//host/share" "./dir/" "dir/#L1" ".." "docs/*.md" "x...y" example.org/deploy#L10` +
		" \"\x00bad\" \"" + strings.Repeat(
		"a",
		MaxPathBytes+1,
	) +
		"\" `go test ./foo.go? ./bar.go`\n\"several\nwords\""
	// Act on the transcript candidates.
	var found []string
	for raw := range Resolve(PlainTargets(input), "/repo", "") {
		found = append(found, raw)
	}
	// Assert invalid whole spans do not suppress a valid inner token.
	require.Equal(t, []string{"./foo.go", "./bar.go"}, found)
}

// TestMarkdownSchemes keeps original destinations while resolving single-slash paths locally.
func TestMarkdownSchemes(t *testing.T) {
	t.Parallel()
	// Arrange links, an autolink and images alongside remote and standard file URIs.
	const markdown = "[open](vscode:/tmp/a%20b.html) ![preview](sandbox:/tmp/a.png) " +
		"<custom+v1:/tmp/a.go> <img src=\"other:/tmp/b.png\"> " +
		"[web](https://example.org/a) ![remote](custom://host/a.png) [file](file:///tmp/c)"

	// Act through the renderer's file mapping.
	paths := make(map[string]string)
	for raw, ref := range Resolve(MarkdownTargets(markdown), "/repo", "") {
		paths[raw] = ref.Path
	}

	// Assert only local destinations receive a path, independent of the working directory.
	require.Equal(t, map[string]string{
		"vscode:/tmp/a%20b.html": "/tmp/a b.html",
		"sandbox:/tmp/a.png":     "/tmp/a.png",
		"custom+v1:/tmp/a.go":    "/tmp/a.go",
		"other:/tmp/b.png":       "/tmp/b.png",
		"file:///tmp/c":          "/tmp/c",
	}, paths)
}

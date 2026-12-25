//go:build !integration

package fileref

import (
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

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
				MarkdownTargets("`"+raw+"`", false),
				MarkdownTargets("[source]("+raw+")", false),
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

//go:build !integration

package theme

import (
	"testing"

	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// TestThemeCatalog checks that the actual registry selects usable chrome colors throughout the catalog.
func TestThemeCatalog(t *testing.T) {
	t.Parallel()
	// Arrange the current embedded registry and the monitor's discovery result.
	names := Names()
	for _, name := range styles.Names() {
		require.Contains(t, names, name)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Act by selecting the name exactly as listed to the user.
			p, err := Select(name)
			require.NoError(t, err)
			// Assert the divider recedes behind both pane borders and metadata behind role text.
			background := p.colors[ToneCanvas]
			require.Greater(t, contrast(p.colors[ToneDivider], background), 1.0)
			require.Less(t, contrast(p.colors[ToneDivider], background), contrast(p.colors[ToneBorder], background))
			require.Less(t, contrast(p.colors[ToneDivider], background), contrast(p.colors[ToneAccent], background))
			require.Greater(t, contrast(p.colors[ToneText], background), contrast(p.colors[ToneMuted], background))
			if name != "terminal" {
				require.GreaterOrEqual(t, contrast(p.colors[ToneText], p.colors[ToneFocusedBackground]), 4.5)
			}
		})
	}
}

// TestDefaultTheme uses terminal colors for an unset preference and rejects noncanonical spellings.
func TestDefaultTheme(t *testing.T) {
	t.Parallel()
	// Act and assert the two ways of choosing terminal produce native ANSI styling.
	p, err := Select(Default)
	require.NoError(t, err)
	require.IsType(t, ansi.BasicColor(0), p.colors[ToneAccent])
	// Act and assert unknown names cannot use Chroma's fallback style or a non-color mode.
	for _, name := range []string{"", "Nord", "nord ", "ascii", "notty"} {
		_, err := Select(name)
		require.ErrorContains(t, err, name)
	}
}

// TestCleanAndSingleLine verifies ANSI/control stripping, newline retention, and single-line folding.
func TestCleanAndSingleLine(t *testing.T) {
	t.Parallel()
	// Arrange text containing ANSI escapes, CRLF, tabs, and non-newline control runes.
	const raw = "hello\x1b[31m\t\r\nworld\x07\x1b[2J"

	// Act by cleaning for multiline display and collapsing for single-line labels.
	cleaned := Clean(raw)
	folded := SingleLine(raw)

	// Assert Clean keeps newlines and expands tabs while SingleLine collapses all whitespace.
	require.Equal(t, "hello    \nworld", cleaned)
	require.Equal(t, "hello world", folded)
}

// BenchmarkSelectTheme measures uncached monitor palette derivation from the embedded presets.
func BenchmarkSelectTheme(b *testing.B) {
	for _, name := range []string{"terminal", "tokyo-night", "catppuccin-latte", "nord", "bw"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				_, err := Select(name)
				require.NoError(b, err)
			}
		})
	}
}

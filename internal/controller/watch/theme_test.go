//go:build !integration

package watch

import (
	"testing"

	"github.com/alecthomas/chroma/v2/styles"
	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/x/ansi"
)

// TestThemeCatalog checks that the actual registry selects usable chrome colors throughout the catalog.
func TestThemeCatalog(t *testing.T) {
	t.Parallel()
	// Arrange the current embedded registry and the monitor's discovery result.
	names := ThemeNames()
	for _, name := range styles.Names() {
		require.Contains(t, names, name)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Act by selecting the name exactly as listed to the user.
			p, err := SelectTheme(name)
			require.NoError(t, err)
			// Assert the divider recedes behind both pane borders and metadata behind role text.
			background := p.colors[canvas]
			require.Greater(t, contrast(p.colors[divider], background), 1.0)
			require.Less(t, contrast(p.colors[divider], background), contrast(p.colors[border], background))
			require.Less(t, contrast(p.colors[divider], background), contrast(p.colors[accent], background))
			require.Greater(t, contrast(p.colors[textTone], background), contrast(p.colors[muted], background))
			if name != "terminal" {
				require.GreaterOrEqual(t, contrast(p.colors[textTone], p.colors[focusedBackground]), 4.5)
			}
		})
	}
}

// TestDefaultTheme uses terminal colors for an unset preference and rejects noncanonical spellings.
func TestDefaultTheme(t *testing.T) {
	t.Parallel()
	// Act and assert the two ways of choosing terminal produce native ANSI styling.
	p, err := SelectTheme(DefaultTheme)
	require.NoError(t, err)
	require.IsType(t, ansi.BasicColor(0), p.colors[accent])
	// Act and assert unknown names cannot use Chroma's fallback style or a non-color mode.
	for _, name := range []string{"", "Nord", "nord ", "ascii", "notty"} {
		_, err := SelectTheme(name)
		require.ErrorContains(t, err, name)
	}
}

// BenchmarkSelectTheme measures uncached monitor palette derivation from the embedded presets.
func BenchmarkSelectTheme(b *testing.B) {
	for _, name := range []string{"terminal", "tokyo-night", "catppuccin-latte", "nord", "bw"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				_, err := SelectTheme(name)
				require.NoError(b, err)
			}
		})
	}
}

// testWatchTheme returns the default monitor theme for tests of presentation and interaction.
func testWatchTheme(t *testing.T) *Theme {
	t.Helper()
	p, err := SelectTheme(DefaultTheme)
	require.NoError(t, err)
	return p
}

//go:build !integration

package watch

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// TestListThemes verifies available theme names are printed one per line.
func TestListThemes(t *testing.T) {
	t.Parallel()
	// Arrange an output buffer for theme listing.
	var out bytes.Buffer

	// Act by writing available themes.
	err := ListThemes(&out)

	// Assert all registered themes are written newline-separated with a trailing newline.
	require.NoError(t, err)
	require.Equal(t, strings.Join(theme.Names(), "\n")+"\n", out.String())
}

// TestServiceRunValidatesThemeAndTerminal verifies theme resolution precedes TTY validation.
func TestServiceRunValidatesThemeAndTerminal(t *testing.T) {
	t.Parallel()
	// Arrange a watch service whose usecase must never be called when validation fails.
	ctrl := gomock.NewController(t)
	uc := NewMockUsecase(ctrl)
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = inR.Close()
		_ = inW.Close()
	})
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = outR.Close()
		_ = outW.Close()
	})

	// Act by invoking Run with an unknown theme name in preferences.
	err = New(uc).Run(t.Context(), ThemePreference{
		Theme:      mo.Some("nonexistent-theme"),
		ConfigPath: "/tmp/subfleet.yaml",
	}, inR, outW)

	// Assert the formatted configuration theme error is returned before checking TTY.
	require.ErrorContains(t, err, `configuration "/tmp/subfleet.yaml"`)
	require.ErrorContains(t, err, "run sfw --list-themes to list available themes")

	// Act by invoking Run with default theme preference and non-TTY pipes.
	err = New(uc).Run(t.Context(), ThemePreference{
		Theme:      mo.None[string](),
		ConfigPath: "",
	}, inR, outW)

	// Assert the interactive terminal error is returned immediately without calling uc.Open.
	require.EqualError(t, err, "watch requires an interactive terminal")
}

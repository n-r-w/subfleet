//go:build integration

package watch

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestWatchThemeFiles distinguishes the absent implicit config from explicit open and decode errors.
func TestWatchThemeFiles(t *testing.T) {
	t.Parallel()
	// Arrange an isolated path representing the resolved implicit config path.
	path := filepath.Join(t.TempDir(), "config.yaml")

	// Act and assert this path uses the default only when its absence is implicit.
	preferences, err := loadThemePreference(path, false)
	require.NoError(t, err)
	require.Equal(t, ThemePreferences{
		Theme: mo.None[string](),
		Path:  path,
	}, preferences)
	_, err = LoadThemePreference(path)
	var cause *fs.PathError
	require.ErrorAs(t, err, &cause)
	require.Equal(t, path, cause.Path)
	require.ErrorIs(t, err, fs.ErrNotExist)

	// Arrange settings watch cannot use and must not decode or resolve.
	const daemon = "server: [not, a, server]\nbackends: unavailable\nagents: [{instructions_file: not-present}]\n"
	for _, tc := range []struct {
		yaml  string
		theme string
	}{
		{yaml: "# empty\n", theme: ""},
		{yaml: daemon, theme: ""},
		{yaml: "watch: {theme: dracula}\n", theme: ""},
		{yaml: daemon + "terminal_monitor: {theme: tokyo-night}\n", theme: "tokyo-night"},
		{yaml: daemon + "terminal_monitor: {theme: dracula}\n", theme: "dracula"},
		{yaml: daemon + "terminal_monitor: {theme: terminal}\n", theme: "terminal"},
		{yaml: daemon + "terminal_monitor: {theme: catppuccin-latte}\n", theme: "catppuccin-latte"},
	} {
		require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0o600))

		// Act and assert only watch's preference determines the result.
		got, err := LoadThemePreference(path)
		require.NoError(t, err)
		require.Equal(t, ThemePreferences{
			Theme: mo.EmptyableToOption(tc.theme),
			Path:  path,
		}, got)
	}

	// Arrange, act and assert a broken theme value keeps the YAML decode cause.
	require.NoError(t, os.WriteFile(path, []byte("terminal_monitor: {theme: [dracula]}\n"), 0o600))
	_, err = LoadThemePreference(path)
	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "cannot unmarshal !!seq")
}

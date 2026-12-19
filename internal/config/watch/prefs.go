// Package watch reads watch-specific user preferences from Subfleet configuration files.
package watch

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
)

// ThemePreferences contains the monitor's theme preference and the path it came from.
type ThemePreferences struct {
	// Theme holds the configured theme name when set in terminal_monitor.theme.
	Theme mo.Option[string]
	// Path is the resolved configuration file path inspected for preferences.
	Path string
}

// LoadThemePreference reads only the watch theme preference from the selected Subfleet configuration.
func LoadThemePreference(path string) (ThemePreferences, error) {
	if path == "" {
		return loadThemePreference(env.DefaultPath, false)
	}
	return loadThemePreference(path, true)
}

// loadThemePreference treats a missing implicit file as an unset preference.
func loadThemePreference(path string, explicit bool) (ThemePreferences, error) {
	path, err := env.ResolvePath(path, "")
	if err != nil {
		return ThemePreferences{}, fmt.Errorf("resolve watch configuration path: %w", err)
	}
	var doc struct {
		TerminalMonitor struct {
			Theme *string `yaml:"theme"`
		} `yaml:"terminal_monitor"`
	}
	if readErr := fields.ReadFile(path, &doc); readErr != nil {
		if (!explicit && errors.Is(readErr, fs.ErrNotExist)) || errors.Is(readErr, io.EOF) {
			return ThemePreferences{
				Theme: mo.None[string](),
				Path:  path,
			}, nil
		}
		return ThemePreferences{}, readErr
	}
	return ThemePreferences{
		Theme: mo.PointerToOption(doc.TerminalMonitor.Theme),
		Path:  path,
	}, nil
}

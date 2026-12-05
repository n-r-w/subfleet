package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/samber/mo"
)

// WatchPreferences contains the monitor's preference and the path it came from.
type WatchPreferences struct {
	Theme mo.Option[string]
	Path  string
}

// LoadWatchTheme reads only the watch preference from the selected Subfleet configuration.
func LoadWatchTheme(path string) (WatchPreferences, error) {
	if path == "" {
		return loadWatchTheme(DefaultPath, false)
	}
	return loadWatchTheme(path, true)
}

// loadWatchTheme treats a missing implicit file as an unset preference.
func loadWatchTheme(path string, explicit bool) (WatchPreferences, error) {
	path, err := resolvePath(path, "")
	if err != nil {
		return WatchPreferences{}, fmt.Errorf("resolve watch configuration path: %w", err)
	}
	var doc struct {
		Watch struct {
			Theme *string `yaml:"theme"`
		} `yaml:"watch"`
	}
	if readErr := readYAML(path, &doc); readErr != nil {
		if (!explicit && errors.Is(readErr, fs.ErrNotExist)) || errors.Is(readErr, io.EOF) {
			return WatchPreferences{
				Theme: mo.None[string](),
				Path:  path,
			}, nil
		}
		return WatchPreferences{}, readErr
	}
	return WatchPreferences{
		Theme: mo.PointerToOption(doc.Watch.Theme),
		Path:  path,
	}, nil
}

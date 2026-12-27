//go:build integration

package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// RewriteConfig replaces one exact literal fragment of the private daemon configuration.
func (h *Daemon) RewriteConfig(from, to string) error {
	data, err := os.ReadFile(filepath.Join(h.dir, configFile))
	if err != nil {
		return err
	}
	cfg := string(data)
	if from == "" || strings.Count(cfg, from) != 1 {
		return fmt.Errorf("reload fixture config must contain exactly one %q", from)
	}
	return WriteConfig(h.dir, strings.Replace(cfg, from, to, 1))
}

// WriteFile replaces a case file or signals a FIFO whose reader must already be present.
func WriteFile(dir, path, content string) error {
	if !filepath.IsLocal(path) {
		return fmt.Errorf("invalid reload fixture path %q", path)
	}
	// A failed child can leave its FIFO behind. Never wait for another reader to appear.
	file, err := os.OpenFile(filepath.Join(dir, path), os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	return errors.Join(err, file.Close())
}

// RenamePath moves an entry between case-relative paths.
func RenamePath(dir, from, to string) error {
	if !filepath.IsLocal(from) || !filepath.IsLocal(to) {
		return fmt.Errorf("invalid reload fixture paths %q and %q", from, to)
	}
	return os.Rename(filepath.Join(dir, from), filepath.Join(dir, to))
}

// LinkDirectory creates a directory and its case-relative alias.
func LinkDirectory(dir, target, alias string) error {
	if !filepath.IsLocal(target) || !filepath.IsLocal(alias) {
		return fmt.Errorf("invalid reload fixture alias %q -> %q", alias, target)
	}
	target = filepath.Join(dir, target)
	if err := os.MkdirAll(target, 0o700); err != nil {
		return err
	}
	return os.Symlink(target, filepath.Join(dir, alias))
}

// ReadFileNames lists names at a case-relative path except for the given names.
func ReadFileNames(dir, path string, exclude []string) ([]string, error) {
	if !filepath.IsLocal(path) {
		return nil, fmt.Errorf("invalid reload fixture path %q", path)
	}
	entries, err := os.ReadDir(filepath.Join(dir, path))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !slices.Contains(exclude, entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

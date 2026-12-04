package tmux

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
)

// Prune removes only unchanged files installed by this daemon and no longer selected by any launch.
func (s *Service) Prune(ctx context.Context, cfg config.Config, retained []driver.AgentReference) error {
	if len(s.installed) == 0 {
		return nil
	}
	paths, err := s.referencedPaths(cfg, retained)
	if err != nil {
		return err
	}
	keep, err := resolveReferences(ctx, paths)
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, path := range slices.Sorted(maps.Keys(s.installed)) {
		if contextErr := ctx.Err(); contextErr != nil {
			return errors.Join(cleanupErr, contextErr)
		}
		done, pruneErr := s.installed[path].prune(path, keep)
		cleanupErr = errors.Join(cleanupErr, pruneErr)
		if done {
			delete(s.installed, path)
		}
	}
	return cleanupErr
}

// resolveReferences compares file identity, not case or spelling of directory paths.
func resolveReferences(ctx context.Context, paths map[string]struct{}) ([]os.FileInfo, error) {
	files := make([]os.FileInfo, 0, len(paths))
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("inspect retained managed target %q: %w", path, err)
		default:
			files = append(files, info)
		}
	}
	return files, nil
}

// prune forgets replaced or edited files and retries genuine cleanup failures on a later reload.
func (d installedDefinition) prune(path string, keep []os.FileInfo) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // A previously known directory can be temporarily unavailable.
	}
	if err != nil {
		return false, fmt.Errorf("inspect installed managed definition %q: %w", path, err)
	}
	if !d.matches(info) {
		return true, nil
	}
	if slices.ContainsFunc(keep, func(ref os.FileInfo) bool { return os.SameFile(info, ref) }) {
		return false, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // This path was exclusively installed by this daemon.
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read installed managed definition %q: %w", path, err)
	}
	if sha256.Sum256(data) != d.digest {
		return true, nil
	}
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("recheck installed managed definition %q: %w", path, err)
	}
	if !d.matches(current) {
		return true, nil
	}
	if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return false, fmt.Errorf("prune managed definition: %w", removeErr)
	}
	return true, nil
}

// matches rejects a replaced file or a changed revision before content comparison.
func (d installedDefinition) matches(info os.FileInfo) bool {
	return info.Mode().IsRegular() && os.SameFile(d.file, info) &&
		d.file.Size() == info.Size() && d.file.ModTime().Equal(info.ModTime())
}

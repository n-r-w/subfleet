package projectdir

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// HomePath returns the absolute host prefix used for browsing and file references.
func HomePath() mo.Option[string] {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return mo.None[string]()
	}
	return mo.Some(filepath.Clean(home))
}

// ListDirectories follows directory links while preserving their names for parent navigation.
func (s *Service) ListDirectories(
	ctx context.Context,
	targetPath string,
	showHidden bool,
) (workbench.DirectoryListing, error) {
	home := HomePath().OrEmpty()
	if strings.TrimSpace(targetPath) == "" {
		targetPath = cmp.Or(home, string(filepath.Separator))
	}
	if !filepath.IsAbs(targetPath) {
		return workbench.DirectoryListing{}, fmt.Errorf(
			"%w: path %q must be absolute",
			workbench.ErrInvalidDirectory,
			targetPath,
		)
	}
	path, err := s.listingPath(targetPath)
	if err != nil {
		return workbench.DirectoryListing{}, listingError(err)
	}
	children, err := os.ReadDir(path)
	if err != nil {
		return workbench.DirectoryListing{}, listingError(err)
	}
	entries := make([]workbench.DirectoryEntry, 0)
	for _, child := range children {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return workbench.DirectoryListing{}, ctxErr
		}
		if !showHidden && strings.HasPrefix(child.Name(), ".") {
			continue
		}
		childPath := filepath.Join(path, child.Name())
		if !child.IsDir() {
			if child.Type()&os.ModeSymlink == 0 {
				continue
			}
			info, statErr := os.Stat(childPath)
			if statErr != nil || !info.IsDir() {
				continue
			}
		}
		_, gitErr := os.Stat(filepath.Join(childPath, gitDir))
		entries = append(entries, workbench.DirectoryEntry{
			Name:  child.Name(),
			Path:  childPath,
			IsGit: gitErr == nil,
		})
	}
	// ReadDir supplies exact-name order, retained for entries with equal folded names.
	slices.SortStableFunc(entries, func(a, b workbench.DirectoryEntry) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	parent := filepath.Dir(path)
	return workbench.DirectoryListing{
		Path:       path,
		HomePath:   home,
		ParentPath: mo.TupleToOption(parent, parent != path),
		IsRoot:     parent == path,
		Entries:    entries,
	}, nil
}

// FilterExistingDirectories returns live directory paths in input order without duplicates.
func (*Service) FilterExistingDirectories(ctx context.Context, paths []string) []string {
	live := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			live = append(live, path)
		}
	}
	return live
}

// listingPath resolves parent-segment traversal physically while keeping ordinary paths lexical.
func (s *Service) listingPath(target string) (string, error) {
	// The host must follow links before evaluating parent segments, just as at launch.
	if slices.Contains(strings.Split(target, string(filepath.Separator)), "..") {
		return s.ResolveWorkingDirectory(target)
	}
	return filepath.Clean(target), nil
}

// listingError wraps expected filesystem input errors with workbench.ErrInvalidDirectory.
func listingError(err error) error {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.EINVAL) {
		return fmt.Errorf("%w: %w", workbench.ErrInvalidDirectory, err)
	}
	return err
}

package projectdir

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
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

// HostUser returns the daemon's OS username when known.
func HostUser() mo.Option[string] {
	return resolveHostUser(user.Current, os.Getenv)
}

// hostUserEnv is the fallback environment key for the daemon username.
const hostUserEnv = "USER"

// resolveHostUser prefers the OS account over the environment fallback.
func resolveHostUser(current func() (*user.User, error), getenv func(string) string) mo.Option[string] {
	if account, err := current(); err == nil {
		if username := strings.TrimSpace(account.Username); username != "" {
			return mo.Some(username)
		}
	}
	return mo.EmptyableToOption(strings.TrimSpace(getenv(hostUserEnv)))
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
	browser := NewBrowser(s.files, home)
	physical, path, traversal, err := browser.hostDirectory(targetPath)
	if err != nil {
		return workbench.DirectoryListing{}, listingError(fmt.Errorf("list directory %q: %w", targetPath, err))
	}
	children, err := hostEntryNames(physical)
	if err != nil {
		return workbench.DirectoryListing{}, listingError(err)
	}
	entries := make([]workbench.DirectoryEntry, 0)
	for _, name := range children {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return workbench.DirectoryListing{}, ctxErr
		}
		if !utf8.ValidString(name) || (!showHidden && strings.HasPrefix(name, ".")) {
			continue
		}
		childPath := filepath.Join(path, name)
		childPhysical := filepath.Join(physical, name)
		childTraversal := appendHostName(traversal, name)
		info, statErr := browser.hostChild(childPhysical, childTraversal)
		if statErr != nil || !info.IsDir() {
			continue
		}
		_, _, gitErr := s.files.ResolvePath(appendHostName(childTraversal, gitDir))
		entries = append(entries, workbench.DirectoryEntry{
			Name:  name,
			Path:  childPath,
			IsGit: gitErr == nil,
		})
	}
	slices.SortFunc(entries, func(a, b workbench.DirectoryEntry) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name),
		)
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
func (s *Service) FilterExistingDirectories(ctx context.Context, paths []string) []string {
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
		if _, info, err := s.files.ResolvePath(path); err == nil && info.IsDir() {
			live = append(live, path)
		}
	}
	return live
}

// listingError wraps expected filesystem input errors with workbench.ErrInvalidDirectory.
func listingError(err error) error {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, filebrowser.ErrProtected) || errors.Is(err, filebrowser.ErrNotDirectory) {
		return fmt.Errorf("%w: %w", workbench.ErrInvalidDirectory, err)
	}
	return err
}

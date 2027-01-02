package projectdir

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Browser result limits distinguish folder browsing from interactive completion.
const (
	folderLimit     = 2000
	completionLimit = 100
	homePrefix      = "~/"
)

// ListHostEntries lists immediate children of an absolute or home-relative path.
func (s *Browser) ListHostEntries(
	ctx context.Context,
	rawPath string,
	showHidden, dirsOnly bool,
	prefix mo.Option[string],
) (filebrowser.HostListing, error) {
	if strings.TrimSpace(rawPath) == "" {
		rawPath = cmp.Or(s.homePath, string(filepath.Separator))
	}
	rawPath, err := s.expandHostPath(rawPath)
	if err != nil {
		return filebrowser.HostListing{}, err
	}
	physical, display, err := s.hostDirectory(rawPath)
	if err != nil {
		return filebrowser.HostListing{}, err
	}
	entries, err := readHostEntries(ctx, physical, display, showHidden, dirsOnly, prefix.OrEmpty())
	if err != nil {
		return filebrowser.HostListing{}, err
	}
	parent := filepath.Dir(display)
	limit := folderLimit
	if dirsOnly || prefix.IsSome() {
		limit = completionLimit
	}
	return filebrowser.HostListing{
		Path:       display,
		ParentPath: mo.TupleToOption(parent, parent != display),
		IsRoot:     parent == display,
		HomePath:   s.homePath,
		Entries:    entries[:min(len(entries), limit)],
		Truncated:  len(entries) > limit,
	}, nil
}

// ResolveHostPath returns a physical regular file path.
func (s *Browser) ResolveHostPath(rawPath string) (string, error) {
	rawPath, err := s.expandHostPath(rawPath)
	if err != nil {
		return "", err
	}
	physical, info, err := s.files.ResolvePath(rawPath)
	if err != nil {
		return "", browserHostError(err)
	}
	if !info.Mode().IsRegular() {
		return "", filebrowser.ErrNotRegular
	}
	return physical, nil
}

// expandHostPath expands home without collapsing raw parent traversals.
func (s *Browser) expandHostPath(path string) (string, error) {
	switch {
	case path == "~":
		path = s.homePath
	case strings.HasPrefix(path, homePrefix) && s.homePath != "":
		path = strings.TrimSuffix(s.homePath, "/") + "/" + strings.TrimPrefix(path, homePrefix)
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", filebrowser.ErrInvalidPath
	}
	return path, nil
}

// hostDirectory keeps separate spellings for navigation and filesystem access when raw contains parent traversals.
func (s *Browser) hostDirectory(raw string) (physical, display string, err error) {
	physical, info, err := s.files.ResolvePath(raw)
	if err != nil {
		return "", "", browserHostError(err)
	}
	if !info.IsDir() {
		return "", "", filebrowser.ErrNotDirectory
	}
	// Lexically cleaning a symlink followed by dot-dot can name a different directory.
	display = filepath.Clean(raw)
	if slices.Contains(strings.Split(raw, "/"), "..") {
		return physical, physical, nil
	}
	return physical, display, nil
}

// browserHostError maps invalid path and directory errors to browser outcomes.
func browserHostError(err error) error {
	switch {
	case errors.Is(err, webfile.ErrInvalidPath):
		return errors.Join(filebrowser.ErrInvalidPath, err)
	case errors.Is(err, syscall.ENOTDIR):
		return errors.Join(filebrowser.ErrNotDirectory, err)
	default:
		return err
	}
}

// readHostEntries filters immediate children before sorting and truncation.
func readHostEntries(
	ctx context.Context,
	physical, display string,
	showHidden, dirsOnly bool,
	prefix string,
) ([]filebrowser.Entry, error) {
	children, err := hostEntryNames(physical)
	if err != nil {
		return nil, err
	}
	entries := make([]filebrowser.Entry, 0)
	query := strings.ToLower(prefix)
	for _, name := range children {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if !utf8.ValidString(name) || (!showHidden && strings.HasPrefix(name, ".")) ||
			!strings.Contains(strings.ToLower(name), query) {
			continue
		}
		path := filepath.Join(display, name)
		info, childErr := os.Stat(filepath.Join(physical, name))
		if unavailableHostChild(childErr) {
			continue
		}
		if childErr != nil {
			return nil, childErr
		}
		if info.IsDir() || (!dirsOnly && info.Mode().IsRegular()) {
			entries = append(entries, browserEntry(name, path, path, info))
		}
	}
	sortEntries(entries, query)
	return entries, nil
}

// unavailableHostChild skips broken links and inaccessible entries without hiding their siblings.
func unavailableHostChild(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP)
}

// hostEntryNames avoids implicit entry stat calls on filesystems that do not report entry types.
func hostEntryNames(physical string) (_ []string, err error) {
	//nolint:gosec // The directory was resolved before listing.
	dir, err := os.Open(physical)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	return dir.Readdirnames(-1)
}

// sortEntries orders folders before files, then prefix hits and case-folded names.
func sortEntries(entries []filebrowser.Entry, prefix string) {
	slices.SortFunc(entries, func(a, b filebrowser.Entry) int {
		if a.Kind != b.Kind {
			if a.Kind == filebrowser.Directory {
				return -1
			}
			return 1
		}
		lowerA, lowerB := strings.ToLower(a.Name), strings.ToLower(b.Name)
		startsA, startsB := strings.HasPrefix(lowerA, prefix), strings.HasPrefix(lowerB, prefix)
		if startsA != startsB {
			if startsA {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(lowerA, lowerB), cmp.Compare(a.Name, b.Name))
	})
}

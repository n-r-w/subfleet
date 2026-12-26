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

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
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
	entries, err := s.readHostEntries(ctx, physical, display, showHidden, dirsOnly, prefix.OrEmpty())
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

// ResolveHostPath returns a policy-checked regular file path.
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

// hostDirectory resolves the physical directory while retaining ordinary alias paths for navigation.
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
		display = physical
	}
	return physical, display, nil
}

// browserHostError maps host policy and directory errors to browser outcomes.
func browserHostError(err error) error {
	switch {
	case hostfile.IsProtected(err):
		return errors.Join(filebrowser.ErrProtected, err)
	case errors.Is(err, syscall.ENOTDIR):
		return errors.Join(filebrowser.ErrNotDirectory, err)
	default:
		return err
	}
}

// readHostEntries filters immediate children before sorting and truncation.
func (s *Browser) readHostEntries(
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
		if (!showHidden && strings.HasPrefix(name, ".")) || !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		path := filepath.Join(display, name)
		info, childErr := s.hostChild(filepath.Join(physical, name), path)
		if unavailableEntry(childErr) {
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

// hostEntryNames avoids implicit entry stat calls on filesystems that do not report entry types.
func hostEntryNames(physical string) (_ []string, err error) {
	//nolint:gosec // The directory was resolved under host policy before listing.
	dir, err := os.Open(physical)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	return dir.Readdirnames(-1)
}

// hostChild applies lexical and physical policy before probing a candidate or following its link.
func (s *Browser) hostChild(physical, lexical string) (fs.FileInfo, error) {
	if s.files.IsDenied(lexical) || s.files.IsDenied(physical) {
		return nil, filebrowser.ErrProtected
	}
	info, err := os.Lstat(physical)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return info, nil
	}
	_, info, err = s.files.ResolvePath(physical)
	return info, browserHostError(err)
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

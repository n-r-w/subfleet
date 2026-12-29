package filebrowser

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/samber/lo"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// SearchLimit bounds the number of returned project matches.
const SearchLimit = 100

// FileTree lists one directory in the verified working directory.
func (s *Service) FileTree(
	ctx context.Context,
	target web.FileBrowserTarget, path string,
	includeIgnored, membershipOnly bool,
) (web.ProjectTreeResult, error) {
	root, err := s.checkoutDirectory(ctx, webfile.NewBrowserOpenOwner(target))
	if err != nil {
		return web.ProjectTreeResult{}, listingError(err)
	}
	listing, err := s.files.ListProjectTree(ctx, root, path, includeIgnored, membershipOnly)
	if err != nil {
		return web.ProjectTreeResult{}, listingError(err)
	}
	return web.ProjectTreeResult{
		RootPath:  listing.RootPath,
		Path:      listing.Path,
		Entries:   mapEntries(listing.Entries),
		Truncated: listing.Truncated,
	}, nil
}

// SearchFiles returns ranked entries in the verified working directory.
func (s *Service) SearchFiles(
	ctx context.Context,
	target web.FileBrowserTarget, query string,
	includeIgnored, membershipOnly bool,
) (web.ProjectSearchResult, error) {
	if strings.ContainsRune(query, 0) {
		return web.ProjectSearchResult{}, web.ErrBrowserInvalidInput
	}
	root, err := s.checkoutDirectory(ctx, webfile.NewBrowserOpenOwner(target))
	if err != nil {
		return web.ProjectSearchResult{}, listingError(err)
	}
	listing, err := s.files.SearchProjectFiles(ctx, root, query, includeIgnored, membershipOnly, SearchLimit)
	if err != nil {
		return web.ProjectSearchResult{}, listingError(err)
	}
	return web.ProjectSearchResult{
		RootPath:  listing.RootPath,
		Entries:   mapEntries(listing.Entries),
		Truncated: listing.Truncated,
	}, nil
}

// FileDecorations reads visible Git markers using the same Files root as listing and search.
func (s *Service) FileDecorations(
	ctx context.Context,
	target web.FileBrowserTarget,
	paths []string,
) (web.FileDecorations, error) {
	root, err := s.checkoutDirectory(ctx, webfile.NewBrowserOpenOwner(target))
	if err != nil {
		return web.FileDecorations{}, listingError(err)
	}
	result, err := s.files.DecorateProjectFiles(ctx, root, paths)
	return web.FileDecorations{
		Entries: lo.MapValues(result.Entries, func(item Decoration, _ string) web.FileDecoration {
			return web.FileDecoration(item)
		}),
		Restricted: result.Restricted,
		Error:      result.Error,
	}, listingError(err)
}

// ListHostEntries lists immediate host entries independently of any task checkout.
func (s *Service) ListHostEntries(
	ctx context.Context,
	path string,
	showHidden, dirsOnly bool,
	prefix mo.Option[string],
) (web.HostEntriesResult, error) {
	listing, err := s.files.ListHostEntries(ctx, path, showHidden, dirsOnly, prefix)
	if err != nil {
		return web.HostEntriesResult{}, listingError(err)
	}
	return web.HostEntriesResult{
		Path:       listing.Path,
		ParentPath: listing.ParentPath,
		IsRoot:     listing.IsRoot,
		HomePath:   listing.HomePath,
		Entries:    mapEntries(listing.Entries),
		Truncated:  listing.Truncated,
	}, nil
}

// mapEntries converts filesystem entries to the browser use case contract.
func mapEntries(entries []Entry) []web.FileBrowserEntry {
	return lo.Map(entries, func(entry Entry, _ int) web.FileBrowserEntry {
		return web.FileBrowserEntry{
			Name:    entry.Name,
			Path:    entry.Path,
			AbsPath: entry.AbsPath,
			Kind:    web.FileEntryKind(entry.Kind),
			Ignored: entry.Ignored,
			Size:    entry.Size,
		}
	})
}

// listingError translates only classification, preserving the original cause for diagnostics.
func listingError(err error) error {
	switch {
	case errors.Is(err, workspace.ErrMissingWorkingDirectory), errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return err
	case errors.Is(err, ErrInvalidPath):
		return errors.Join(web.ErrBrowserInvalidInput, err)
	case errors.Is(err, ErrProtected):
		return errors.Join(web.ErrBrowserProtectedPath, err)
	case errors.Is(err, ErrNotDirectory), errors.Is(err, ErrNotRegular):
		return errors.Join(web.ErrBrowserNotDirectory, err)
	case errors.Is(err, fs.ErrNotExist):
		return errors.Join(web.ErrBrowserNotFound, err)
	case errors.Is(err, fs.ErrPermission):
		return errors.Join(web.ErrBrowserPermissionDenied, err)
	default:
		return err
	}
}

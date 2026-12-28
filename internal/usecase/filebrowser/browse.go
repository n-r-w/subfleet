package filebrowser

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/samber/lo"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// SearchLimit bounds the number of returned project matches.
const SearchLimit = 100

// FileTree lists one directory in the verified working directory.
func (s *Service) FileTree(
	ctx context.Context,
	target web.FileBrowserTarget, path string,
	includeIgnored bool,
) (web.ProjectTreeResult, error) {
	origin := target.Origin()
	root, err := s.checkoutDirectory(ctx, webfile.BrowserOpenOwner{
		OriginKind: origin.Kind,
		OwnerID:    origin.ID,
		WorktreeID: target.WorktreeID,
	})
	if err != nil {
		return web.ProjectTreeResult{}, listingError(err)
	}
	listing, err := s.files.ListProjectTree(ctx, root, path, includeIgnored)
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
	includeIgnored bool,
) (web.ProjectSearchResult, error) {
	if strings.ContainsRune(query, 0) {
		return web.ProjectSearchResult{}, web.ErrBrowserInvalidInput
	}
	origin := target.Origin()
	root, err := s.checkoutDirectory(ctx, webfile.BrowserOpenOwner{
		OriginKind: origin.Kind,
		OwnerID:    origin.ID,
		WorktreeID: target.WorktreeID,
	})
	if err != nil {
		return web.ProjectSearchResult{}, listingError(err)
	}
	listing, err := s.files.SearchProjectFiles(ctx, root, query, includeIgnored, SearchLimit)
	if err != nil {
		return web.ProjectSearchResult{}, listingError(err)
	}
	return web.ProjectSearchResult{
		RootPath:  listing.RootPath,
		Entries:   mapEntries(listing.Entries),
		Truncated: listing.Truncated,
	}, nil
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
	case errors.Is(err, web.ErrBrowserMissingDirectory):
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

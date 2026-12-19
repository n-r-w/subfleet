package workbench

import (
	"context"
	"errors"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// ListDirectories browses the host independently of launch admission and historical origins.
func (s *Service) ListDirectories(ctx context.Context, path string, showHidden bool) (web.DirectoryListing, error) {
	const pathField = "path"
	listing, err := s.dirs.ListDirectories(ctx, path, showHidden)
	if errors.Is(err, ErrInvalidDirectory) {
		return web.DirectoryListing{}, reject(pathField, err, invalid)
	}
	if err != nil {
		return web.DirectoryListing{}, err
	}
	return web.DirectoryListing{
		Path:       listing.Path,
		HomePath:   listing.HomePath,
		ParentPath: listing.ParentPath,
		IsRoot:     listing.IsRoot,
		Entries: lo.Map(listing.Entries, func(entry DirectoryEntry, _ int) web.DirectoryEntry {
			return web.DirectoryEntry(entry)
		}),
	}, nil
}

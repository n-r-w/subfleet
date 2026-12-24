package workbench

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// ListDirectories browses the host independently of launch admission and historical origins.
func (s *Service) ListDirectories(
	ctx context.Context,
	path string,
	showHidden, checkProjects bool,
) (web.DirectoryListing, error) {
	const pathField = "path"
	listing, err := s.dirs.ListDirectories(ctx, path, showHidden)
	if errors.Is(err, ErrInvalidDirectory) {
		return web.DirectoryListing{}, reject(pathField, err, invalid)
	}
	if err != nil {
		return web.DirectoryListing{}, err
	}
	var keys map[string]struct{}
	var parent string
	var enclosing mo.Option[string]
	if checkProjects {
		keys, err = s.workspaces.ExplicitProjectKeys(ctx)
		if err != nil {
			return web.DirectoryListing{}, err
		}
	}
	repositories := make(map[string]mo.Option[string])
	if len(keys) > 0 && len(listing.Entries) > 0 {
		if parent, err = s.dirs.ResolveWorkingDirectory(listing.Path); err == nil {
			enclosing = s.browseRepository(ctx, parent, repositories)
		}
	}
	entries := make([]web.DirectoryEntry, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		entries = append(entries, web.DirectoryEntry{
			Name:         entry.Name,
			Path:         entry.Path,
			IsGit:        entry.IsGit,
			AlreadyAdded: s.alreadyAdded(ctx, entry, parent, enclosing, keys, repositories),
		})
	}
	return web.DirectoryListing{
		Path:       listing.Path,
		HomePath:   listing.HomePath,
		ParentPath: listing.ParentPath,
		IsRoot:     listing.IsRoot,
		Entries:    entries,
	}, nil
}

// alreadyAdded matches canonical directory or repository identity without making browsing fail on a disappearing entry.
func (s *Service) alreadyAdded(
	ctx context.Context, entry DirectoryEntry, parent string, enclosing mo.Option[string],
	keys map[string]struct{}, repositories map[string]mo.Option[string],
) bool {
	if len(keys) == 0 {
		return false
	}
	physical, err := s.dirs.ResolveWorkingDirectory(entry.Path)
	if err != nil {
		return false
	}
	if _, added := keys[projectid.Key("", physical)]; added {
		return true
	}
	common := enclosing
	if entry.IsGit || filepath.Dir(physical) != parent {
		// A nested checkout or escaping link needs its own Git discovery, shared by aliases to the same target.
		common = s.browseRepository(ctx, physical, repositories)
	}
	if common.IsNone() {
		return false
	}
	_, added := keys[projectid.Key(common.OrEmpty(), physical)]
	return added
}

// browseRepository memoizes enclosing Git discovery, including targets with no usable repository.
func (s *Service) browseRepository(
	ctx context.Context, physical string, repositories map[string]mo.Option[string],
) mo.Option[string] {
	if common, cached := repositories[physical]; cached {
		return common
	}
	common, err := s.dirs.ResolveGitCommonDir(ctx, physical)
	if err != nil {
		common = mo.None[string]()
	}
	repositories[physical] = common
	return common
}

package workbench

import (
	"context"
	"errors"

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
	if checkProjects {
		keys, err = s.workspaces.ExplicitProjectKeys(ctx)
		if err != nil {
			return web.DirectoryListing{}, err
		}
	}
	entries := make([]web.DirectoryEntry, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		entries = append(entries, web.DirectoryEntry{
			Name:         entry.Name,
			Path:         entry.Path,
			IsGit:        entry.IsGit,
			AlreadyAdded: checkProjects && s.alreadyAdded(ctx, entry.Path, keys),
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
func (s *Service) alreadyAdded(ctx context.Context, path string, keys map[string]struct{}) bool {
	if len(keys) == 0 {
		return false
	}
	physical, err := s.dirs.ResolveWorkingDirectory(path)
	if err != nil {
		return false
	}
	if _, added := keys[projectid.Key("", physical)]; added {
		return true
	}
	common, err := s.dirs.ResolveGitCommonDir(ctx, physical)
	if err != nil || common.IsNone() {
		return false
	}
	_, added := keys[projectid.Key(common.OrEmpty(), physical)]
	return added
}

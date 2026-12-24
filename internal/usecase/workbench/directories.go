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
	if len(keys) > 0 && len(listing.Entries) > 0 {
		if parent, err = s.dirs.ResolveWorkingDirectory(listing.Path); err == nil {
			enclosing, _ = s.dirs.ResolveGitCommonDir(ctx, parent)
		}
	}
	entries := make([]web.DirectoryEntry, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		entries = append(entries, web.DirectoryEntry{
			Name:         entry.Name,
			Path:         entry.Path,
			IsGit:        entry.IsGit,
			AlreadyAdded: s.alreadyAdded(ctx, entry, parent, enclosing, keys),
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
	ctx context.Context, entry DirectoryEntry, parent string, enclosing mo.Option[string], keys map[string]struct{},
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
	if entry.IsGit {
		common, err = s.dirs.ResolveGitCommonDir(ctx, physical)
	} else if filepath.Dir(physical) != parent {
		// A link leaving the listed directory does not inherit its Git identity.
		return false
	}
	if err != nil || common.IsNone() {
		return false
	}
	_, added := keys[projectid.Key(common.OrEmpty(), physical)]
	return added
}

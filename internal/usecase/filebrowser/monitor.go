package filebrowser

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

var _ liveworkspace.BrowserOwnerResolver = (*Service)(nil)

// ResolveBrowserWatch verifies an existing browser owner and preserves its listing or file boundaries.
func (s *Service) ResolveBrowserWatch(
	ctx context.Context,
	interest web.MonitorInterest,
) (liveworkspace.WatchBinding, error) {
	kind := web.TargetKindTask
	if interest.ProjectKey != "" {
		kind = web.TargetKindProject
	}
	owner := webfile.NewBrowserOpenOwner(web.FileBrowserTarget{
		Kind:         kind,
		TaskID:       interest.TaskID,
		ProjectKey:   interest.ProjectKey,
		SessionID:    mo.EmptyableToOption(interest.SessionID),
		WorktreePath: mo.EmptyableToOption(interest.WorktreePath),
		WorktreeID:   mo.EmptyableToOption(interest.WorktreeID),
	})
	var path string
	var skip func(string) bool
	var err error
	mode := liveworkspace.WatchModeNarrowDir
	switch {
	case interest.Kind == web.MonitorFile:
		mode = liveworkspace.WatchModeNarrowFile
		if interest.Scope == web.MonitorScopeHost {
			path, err = s.ResolveHostFile(ctx, owner, interest.Path)
		} else {
			var resolved webfile.ResolvedProjectFile
			resolved, err = s.ResolveProjectFile(ctx, owner, interest.Path)
			path = resolved.Path
		}
	case interest.Scope == web.MonitorScopeHost:
		if err = s.verifyHostOwner(ctx, owner); err == nil {
			path, err = s.files.ResolveHostDirectory(interest.Path)
		}
	default:
		if interest.Kind == web.MonitorSearch {
			mode = liveworkspace.WatchModeRecursive
		}
		var root string
		if root, err = s.checkoutDirectory(ctx, owner); err == nil {
			path, skip, err = s.files.ResolveProjectDirectory(ctx, root, interest.Path)
		}
	}
	if errors.Is(err, webfile.ErrDenied) {
		err = errors.Join(web.ErrBrowserProtectedPath, err)
	}
	return liveworkspace.WatchBinding{
		InventoryRole: liveworkspace.WatchInventoryNone,
		Path:          path,
		Mode:          mode,
		SkipDir:       skip,
		Hint:          nil,
		Expires:       mo.None[time.Time](),
		GrantOwner:    mo.None[liveworkspace.GrantOwner](),
	}, listingError(err)
}

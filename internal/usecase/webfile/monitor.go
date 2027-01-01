package webfile

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

var _ liveworkspace.FileGrantResolver = (*Service)(nil)

// ResolveGrantWatch snapshots authorization without touching recency or renewing the grant.
func (s *Service) ResolveGrantWatch(ctx context.Context, token string) (liveworkspace.WatchBinding, error) {
	if err := ctx.Err(); err != nil {
		return liveworkspace.WatchBinding{}, err
	}
	g, active := s.grants.snapshot(token)
	if !active {
		return liveworkspace.WatchBinding{}, web.ErrFileGrantInvalid
	}
	if s.reader.IsDenied(g.key.path) {
		return liveworkspace.WatchBinding{}, ErrDenied
	}
	owner, err := s.grantCheckout(ctx, g.key)
	if err != nil {
		return liveworkspace.WatchBinding{}, err
	}
	return liveworkspace.WatchBinding{
		Path:       g.key.path,
		Mode:       liveworkspace.WatchModeNarrowFile,
		SkipDir:    nil,
		Hint:       nil,
		Expires:    mo.Some(g.expiresAt),
		GrantOwner: owner,
	}, nil
}

// LookupGrantLease supplies cache-only lifetime and owner data for a hidden monitor.
func (s *Service) LookupGrantLease(token string) (liveworkspace.GrantLease, bool) {
	g, ok := s.grants.snapshot(token)
	return liveworkspace.GrantLease{
		Expires: g.expiresAt,
		Owner:   g.key.linkedGrantOwner(),
	}, ok
}

// grantCheckout rejects a linked browser grant when its original checkout or physical binding is no longer admitted.
func (s *Service) grantCheckout(ctx context.Context, key grantKey) (mo.Option[liveworkspace.GrantOwner], error) {
	if key.checkoutID == "" {
		return mo.None[liveworkspace.GrantOwner](), nil
	}
	resolved, err := s.resolver.ResolveProjectFile(ctx, BrowserOpenOwner{
		Kind:       BrowserOwnerProject,
		OwnerID:    key.origin.ID,
		WorktreeID: mo.Some(key.checkoutID),
	}, key.relativePath)
	owner := key.linkedGrantOwner()
	// Browser admission checks the registered checkout before inspecting the destination.
	// A missing file in that checkout can still be observed for reappearance.
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, workspace.ErrMissingWorkingDirectory) {
		return owner, nil
	}
	// External grants retain the originating checkout anchor rather than a path beneath that root.
	if err != nil || resolved.Root != key.root || resolved.Path != filepath.Join(key.root, key.relativePath) {
		return mo.None[liveworkspace.GrantOwner](), web.ErrFileGrantInvalid
	}
	return owner, nil
}

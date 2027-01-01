package webfile

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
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
	owner, err := s.grantCheckout(ctx, g.key, true)
	if err != nil {
		return liveworkspace.WatchBinding{}, err
	}
	return liveworkspace.WatchBinding{
		InventoryRole: liveworkspace.WatchInventoryNone,
		Path:          g.key.path,
		Mode:          liveworkspace.WatchModeNarrowFile,
		SkipDir:       nil,
		Hint:          nil,
		Expires:       mo.Some(g.expiresAt),
		GrantOwner:    owner,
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

// grantCheckout rechecks only the admission route that issued the grant.
func (s *Service) grantCheckout(
	ctx context.Context,
	key grantKey,
	watch bool,
) (mo.Option[liveworkspace.GrantOwner], error) {
	var err error
	switch key.admission {
	case grantAdmissionHost:
		return mo.None[liveworkspace.GrantOwner](), nil
	case grantAdmissionProject:
		err = s.verifyProjectGrant(ctx, key)
		// Keep the watch alive without authorizing a read through a missing anchor.
		if errors.Is(err, ErrNotFound) {
			if watch {
				return key.linkedGrantOwner(), nil
			}
			if !key.readOnly() {
				return mo.None[liveworkspace.GrantOwner](), key.hostError(ErrNotFound)
			}
		}
	case grantAdmissionReview:
		err = s.checkouts.VerifyFileRoot(ctx, key.reviewCheckout())
	default:
		return mo.None[liveworkspace.GrantOwner](), web.ErrFileGrantInvalid
	}
	if err != nil {
		return mo.None[liveworkspace.GrantOwner](), web.ErrFileGrantInvalid
	}
	return key.linkedGrantOwner(), nil
}

package liveworkspace

import (
	"context"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// expireGrant joins the monitored worker lifetime before checking whether the lease was extended by a user read.
func (s *Service) expireGrant(state *interestState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.feed.closed || state.feed.interests[state.interest.Key] != state || state.item.Reason == reasonGrant {
		return
	}
	if !state.feed.visible {
		s.rememberGrantLease(state)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.recheckCancel = cancel
	s.workers.Go(func() {
		defer cancel()
		s.refreshGrantDeadline(ctx, state)
	})
}

// rememberGrantLease keeps only cache ownership and expiry for hidden token interests.
func (s *Service) rememberGrantLease(state *interestState) {
	if s.grants != nil {
		if lease, ok := s.grants.LookupGrantLease(state.interest.Token); ok {
			state.grantOwner = lease.Owner
			state.expires = s.clock.AfterFunc(lease.Expires.Sub(s.clock.Now()), func() { s.expireGrant(state) })
			return
		}
	}
	s.release(state)
	s.update(state, web.MonitorUnavailable, reasonGrant, expiredGrantMessage)
}

// refreshGrantDeadline retains renewed grants and signals true expiration without altering the underlying lease.
func (s *Service) refreshGrantDeadline(ctx context.Context, state *interestState) {
	binding, err := s.grants.ResolveGrantWatch(ctx, state.interest.Token)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	state.recheckCancel = nil
	deadline, hasDeadline := binding.Expires.Get()
	if remaining := deadline.Sub(s.clock.Now()); err == nil && hasDeadline && remaining > 0 {
		state.expires = s.clock.AfterFunc(remaining, func() { s.expireGrant(state) })
		return
	}
	s.release(state)
	s.update(state, web.MonitorUnavailable, reasonGrant, expiredGrantMessage)
}

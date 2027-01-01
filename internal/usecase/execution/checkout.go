package execution

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// checkPhysicalCheckout rejects a missing path or one resolving to a different directory.
func (s *Service) checkPhysicalCheckout(path string) error {
	physical, err := s.dirs.ResolveWorkingDirectory(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && physical != path {
		return workspace.ErrWorktreeRemoved
	}
	return err
}

// checkDelegatedCheckout verifies the physical path and, when recorded, its repository identity.
func (s *Service) checkDelegatedCheckout(ctx context.Context, saved SavedLaunch) error {
	path := saved.Request.PhysicalCWD
	if path != "" {
		if err := s.checkPhysicalCheckout(path); err != nil {
			return err
		}
	}
	if saved.GitCommonDir.IsNone() {
		return nil
	}
	if path == "" {
		return workspace.ErrWorktreeRemoved
	}
	live, err := s.dirs.ResolveGitCommonDir(ctx, path)
	if err != nil {
		return err
	}
	if live != saved.GitCommonDir {
		return workspace.ErrWorktreeRemoved
	}
	return nil
}

// ReleaseCheckout closes only the supplied, writer-admitted checkout members without stopping a live turn.
func (s *Service) ReleaseCheckout(ctx context.Context, drain wsuc.CheckoutDrain) error {
	if err := s.enterChat(); err != nil {
		return err
	}
	defer s.actors.Done()
	var failures error
	for _, id := range drain.TaskIDs {
		if err := s.releaseCheckoutChat(ctx, id); err != nil {
			failures = errors.Join(failures, fmt.Errorf("release checkout chat %q: %w", id, err))
		}
	}
	for _, session := range drain.Sessions {
		if err := s.releaseCheckoutSession(ctx, session); err != nil {
			failures = errors.Join(failures, fmt.Errorf("release checkout session %q: %w", session.ID, err))
		}
	}
	return failures
}

// releaseCheckoutChat reconciles an idle managed actor or its durable state, without traversing descendants.
func (s *Service) releaseCheckoutChat(ctx context.Context, id string) error {
	m := &s.managed
	m.mu.Lock()
	a, failed := m.handles[id], m.closeFailure[id]
	m.mu.Unlock()
	if failed != nil {
		return failed
	}
	if a != nil {
		reply := make(chan error, 1)
		select {
		case a.stop <- (stopRequest{
			forceClose: true,
			idleReply:  reply,
		}):
			// The retiring actor may never receive the buffered request.
			select {
			case err := <-reply:
				if err != nil {
					return err
				}
			case <-a.done:
			}
		case <-a.done:
		}
		<-a.done
		if err := errors.Join(a.stopErr, a.fault); err != nil {
			return err
		}
	}
	_, err := m.services.Store.ChangeChat(
		ctx,
		id,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r ManagedRecord) (ManagedChange, error) {
			if r.State.HasWork() || r.State.Stopping {
				return ManagedChange{}, workspace.ErrWorktreeBusy
			}
			if r.State.Status == chat.Ready {
				return releaseChat(r), nil
			}
			return ManagedChange{}, nil
		},
	)
	if err == nil {
		s.managedNotify(id)
	}
	return err
}

// checkCheckoutIdle rechecks durable activity in the actor loop before retiring the bound handle.
func (a *chatActor) checkCheckoutIdle(ctx context.Context) error {
	if a.busy || !a.record.State.ReadyIdle() {
		return workspace.ErrWorktreeBusy
	}
	if err := a.apply(ctx, observeChat); err != nil {
		return err
	}
	if !a.record.State.ReadyIdle() {
		return workspace.ErrWorktreeBusy
	}
	return nil
}

// releaseCheckoutSession routes an idle-only release to the exact admitted session.
func (s *Service) releaseCheckoutSession(ctx context.Context, target wsuc.CheckoutSession) error {
	views, err := s.views.ReadSessions(ctx, target.Owner, target.LocalID)
	if err != nil {
		return err
	}
	if len(views) != 1 || views[0].ID != target.ID {
		return ErrStaleHandle
	}
	view := views[0]
	if view.Attempt.HasActiveWork(view.Status) {
		return workspace.ErrWorktreeBusy
	}
	generation := branch.Generation{
		ID:      target.ID,
		Epoch:   0,
		Attempt: view.Version.AttemptID,
		Action:  "",
	}
	node := branch.Node{
		Generation: generation,
		Name:       "",
		Parent:     "",
		Owner:      target.Owner,
		Local:      target.LocalID,
		Active:     false,
		Preparing:  false,
	}
	var result branch.Result
	if releaseErr := s.stopDelegated(ctx, node, &result, checkoutReleaseCommand); releaseErr != nil {
		return releaseErr
	}
	if result.Retained {
		return workspace.ErrWorktreeBusy
	}
	return s.managed.services.Stops.FinishStopMember(ctx, node, result, settleStop)
}

// dispatchCheckoutRelease refuses to interrupt a delegated actor if its state no longer permits idle release.
func (a *actor) dispatchCheckoutRelease(ctx context.Context, cmd command) {
	if a.busy || a.release != nil || a.view.Attempt.HasActiveWork(a.view.Status) {
		cmd.reply <- commandResult{
			outcome: "",
			err:     workspace.ErrWorktreeBusy,
		}
		return
	}
	a.dispatchStop(ctx, cmd)
}

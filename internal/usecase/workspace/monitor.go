package workspace

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

var (
	_ web.CheckoutStatusUsecase         = (*Service)(nil)
	_ liveworkspace.CheckoutRowResolver = (*Service)(nil)
)

// CheckoutStatus reads one verified checkout without using the workspace roster or task counts.
func (s *Service) CheckoutStatus(ctx context.Context, key string, id, path mo.Option[string]) (WorktreeView, error) {
	p, err := s.resolveProject(ctx, key)
	if err != nil {
		return WorktreeView{}, err
	}
	if selected, ok := path.Get(); ok {
		candidate, verifyErr := s.liveWorktrees.VerifyProjectWorktreePath(ctx, key, selected)
		if verifyErr != nil {
			return WorktreeView{}, verifyErr
		}
		return s.liveStatus(ctx, p, candidate)
	}
	if worktreeID, linked := id.Get(); linked {
		w, readyErr := s.readyWorktree(ctx, key, worktreeID)
		if readyErr != nil {
			return WorktreeView{}, readyErr
		}
		return s.worktreeView(ctx, p, w, true)
	}
	return s.mainView(ctx, p, true)
}

// liveStatus reads display-only status without inventing a registration or repeating inventory.
func (s *Service) liveStatus(ctx context.Context, p workspace.Project, candidate LiveWorktree) (WorktreeView, error) {
	w := mainCheckout(p)
	w.Path = candidate.PhysicalPath
	view := checkoutView(w, candidate.Info)
	err := s.observeCheckoutStatus(ctx, p, &view, mo.Some(candidate.Entry.Locked))
	return view, err
}

// mainView applies the same main-root and redirect verification to single rows and the roster.
func (s *Service) mainView(ctx context.Context, p workspace.Project, withStatus bool) (WorktreeView, error) {
	main, err := s.observeMainCheckout(ctx, p)
	if err != nil {
		return WorktreeView{}, err
	}
	view := checkoutView(mainCheckout(p), main)
	if withStatus && p.IsGit() && !main.MissingOnDisk {
		if statusErr := s.observeCheckoutStatus(ctx, p, &view, mo.None[bool]()); statusErr != nil {
			return WorktreeView{}, statusErr
		}
	}
	return view, nil
}

// ResolveCheckoutWatch verifies only the registered row and rejects a replaced or redirected Git root.
func (s *Service) ResolveCheckoutWatch(ctx context.Context, interest web.MonitorInterest) (string, error) {
	p, err := s.resolveProject(ctx, interest.ProjectKey)
	if err != nil {
		return "", err
	}
	if !p.IsGit() {
		return "", workspace.ErrNotGitProject
	}
	if interest.WorktreePath != "" {
		candidate, verifyErr := s.liveWorktrees.VerifyProjectWorktreePath(ctx, p.Key, interest.WorktreePath)
		return candidate.PhysicalPath, watchBindingError(verifyErr)
	}
	if interest.WorktreeID == "" {
		_, inspectErr := s.inspectProjectMain(ctx, p)
		return p.RootPath, watchBindingError(inspectErr)
	}
	w, err := s.readyWorktree(ctx, p.Key, interest.WorktreeID)
	if err != nil {
		return "", err
	}
	return w.Path, watchBindingError(s.verifyLinkedCheckout(ctx, p, w.Path))
}

// watchBindingError marks a failed live verification as retryable after registry ownership was proven.
func watchBindingError(err error) error {
	if errors.Is(err, workspace.ErrProjectNotFound) || errors.Is(err, workspace.ErrWorktreeRemoved) {
		return errors.Join(workspace.ErrStaleCheckout, err)
	}
	return err
}

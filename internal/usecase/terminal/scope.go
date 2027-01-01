package terminal

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// launchOrigin carries the recorded directory and the policy required by its selected owner.
type launchOrigin struct {
	// target identifies the owner to revalidate before launching.
	target web.ReviewTarget
	// cwd is the recorded canonical directory, even when it no longer exists.
	cwd string
	// checkRoot requires the registered task checkout policy.
	checkRoot bool
	// memberGit records the selected member's additional identity constraint.
	memberGit mo.Option[string]
}

// lookupScope requires live admission only for path selectors without a recorded scope.
func (s *Service) lookupScope(ctx context.Context, target web.ReviewTarget) (launchOrigin, error) {
	if target.WorktreePath.IsSome() {
		cwd, err := s.liveDirectory(ctx, target)
		return launchOrigin{
			target:    target,
			cwd:       cwd,
			checkRoot: false,
			memberGit: mo.None[string](),
		}, err
	}
	switch target.Kind {
	case web.TargetKindProject:
		cwd, err := s.dirs.ProjectCheckoutScope(ctx, target.ProjectKey, target.WorktreeID)
		if err != nil {
			return launchOrigin{}, projectScopeError(err)
		}
		return launchOrigin{
			target:    target,
			cwd:       cwd,
			checkRoot: false,
			memberGit: mo.None[string](),
		}, nil
	case web.TargetKindTask:
		return s.lookupTaskScope(ctx, target)
	default:
		return launchOrigin{}, web.ErrTerminalInvalidInput
	}
}

// liveDirectory verifies a path against the selected owner before any pool access.
func (s *Service) liveDirectory(ctx context.Context, target web.ReviewTarget) (string, error) {
	switch target.Kind {
	case web.TargetKindTask:
		return s.dirs.ResolveTaskWorktreePath(ctx, target.TaskID, target.WorktreePath.OrEmpty())
	case web.TargetKindProject:
		dir, err := s.dirs.ResolveProjectCheckoutDirectory(
			ctx,
			target.ProjectKey,
			target.WorktreeID,
			target.WorktreePath,
		)
		return dir, projectScopeError(err)
	default:
		return "", web.ErrTerminalInvalidInput
	}
}

// lookupTaskScope preserves the exact recorded directory of a selected task member.
func (s *Service) lookupTaskScope(ctx context.Context, target web.ReviewTarget) (launchOrigin, error) {
	root, err := s.dirs.TaskTerminalScope(ctx, target.TaskID)
	if err != nil && !errors.Is(err, workspace.ErrNoWorkingDirectory) {
		return launchOrigin{}, err
	}
	if member, ok := target.SessionID.Get(); ok {
		origin, lookupErr := s.taskMember(ctx, target.TaskID, member)
		if lookupErr != nil {
			return launchOrigin{}, lookupErr
		}
		return launchOrigin{
			target:    target,
			cwd:       origin.PhysicalCWD,
			checkRoot: origin.PhysicalCWD == root,
			memberGit: origin.GitCommonDir,
		}, nil
	}
	if err != nil {
		return launchOrigin{}, err
	}
	return launchOrigin{
		target:    target,
		cwd:       root,
		checkRoot: true,
		memberGit: mo.None[string](),
	}, nil
}

// taskMember reads current ownership and returns the recorded directory evidence.
func (s *Service) taskMember(ctx context.Context, taskID, member string) (SessionOrigin, error) {
	origin, err := s.origins.TaskSessionOrigin(ctx, taskID, member)
	switch {
	case errors.Is(err, ErrUnknownTask):
		return SessionOrigin{}, errors.Join(web.ErrUnknownTask, err)
	case errors.Is(err, ErrUnknownSession):
		return SessionOrigin{}, errors.Join(web.ErrUnknownSession, err)
	case err != nil:
		return SessionOrigin{}, err
	case origin.PhysicalCWD == "":
		return SessionOrigin{}, workspace.ErrNoWorkingDirectory
	default:
		return origin, nil
	}
}

// verify checks current launch eligibility without changing the recorded list scope.
func (s *Service) verify(ctx context.Context, origin launchOrigin) error {
	if origin.target.WorktreePath.IsSome() {
		dir, err := s.liveDirectory(ctx, origin.target)
		if err == nil && dir != origin.cwd {
			return workspace.ErrStaleCheckout
		}
		return err
	}
	// A removal that finished after the drain snapshot may have dropped its guard;
	// the live checks must run after reading that guard to observe the removal.
	guarded, err := s.dirs.CheckLaunchGuarded(ctx, origin.cwd)
	if err != nil {
		return err
	}
	if guarded {
		return web.ErrTerminalLaunchGuarded
	}
	var dir string
	if origin.target.Kind == web.TargetKindProject {
		dir, err = s.dirs.ResolveProjectCheckoutDirectory(
			ctx,
			origin.target.ProjectKey,
			origin.target.WorktreeID,
			origin.target.WorktreePath,
		)
		err = projectScopeError(err)
	} else {
		dir, err = s.verifyTaskScope(ctx, origin)
	}
	if err != nil {
		return err
	}
	if dir != origin.cwd {
		return workspace.ErrStaleCheckout
	}
	return nil
}

// verifyTaskScope revalidates the selected member before checking its directory or shared task root.
func (s *Service) verifyTaskScope(ctx context.Context, origin launchOrigin) (string, error) {
	if member, ok := origin.target.SessionID.Get(); ok {
		live, err := s.taskMember(ctx, origin.target.TaskID, member)
		if err != nil {
			return "", err
		}
		if live.PhysicalCWD != origin.cwd || live.GitCommonDir != origin.memberGit {
			return "", workspace.ErrStaleCheckout
		}
	}
	if origin.checkRoot {
		return s.dirs.VerifyTaskTerminalDirectory(ctx, origin.target.TaskID, origin.memberGit)
	}
	return s.dirs.VerifySessionDirectory(ctx, origin.cwd, origin.memberGit)
}

// projectScopeError maps absent registry entries without masking unexpected storage errors.
func projectScopeError(err error) error {
	switch {
	case errors.Is(err, workspace.ErrProjectNotFound):
		return errors.Join(web.ErrUnknownProject, err)
	case errors.Is(err, workspace.ErrWorktreeNotFound):
		return errors.Join(web.ErrUnknownWorktree, err)
	default:
		return err
	}
}

package terminal

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// launchOrigin carries the recorded scope and the policy required for its selected origin.
type launchOrigin struct {
	// scope identifies retained sessions, even without a live worktree.
	scope scope
	// checkRoot requires the registered task checkout policy.
	checkRoot bool
	// memberGit records the selected member's additional identity constraint.
	memberGit mo.Option[string]
}

// lookupScope reads the registered root and any selected member regardless of filesystem state.
func (s *Service) lookupScope(ctx context.Context, target web.TerminalTarget) (launchOrigin, error) {
	root, err := s.dirs.TaskTerminalScope(ctx, target.TaskID)
	if err != nil && !errors.Is(err, web.ErrBrowserNoWorkingDirectory) {
		return launchOrigin{}, err
	}
	if member, ok := target.SessionID.Get(); ok {
		origin, lookupErr := s.origins.TaskSessionOrigin(ctx, target.TaskID, member)
		switch {
		case errors.Is(lookupErr, ErrUnknownTask):
			return launchOrigin{}, web.ErrUnknownTask
		case errors.Is(lookupErr, ErrUnknownSession):
			return launchOrigin{}, web.ErrUnknownSession
		case lookupErr != nil:
			return launchOrigin{}, lookupErr
		}
		if origin.PhysicalCWD == "" {
			return launchOrigin{}, web.ErrBrowserNoWorkingDirectory
		}
		return launchOrigin{
			scope: scope{
				taskID: target.TaskID,
				cwd:    origin.PhysicalCWD,
			},
			checkRoot: origin.PhysicalCWD == root,
			memberGit: origin.GitCommonDir,
		}, nil
	}
	if err != nil {
		return launchOrigin{}, err
	}
	return launchOrigin{
		scope: scope{
			taskID: target.TaskID,
			cwd:    root,
		},
		checkRoot: true,
		memberGit: mo.None[string](),
	}, nil
}

// verify checks current launch eligibility without changing the recorded list scope.
func (s *Service) verify(ctx context.Context, origin launchOrigin) error {
	if origin.checkRoot {
		dir, err := s.dirs.ResolveTaskDirectory(ctx, origin.scope.taskID)
		if err != nil {
			return err
		}
		if dir != origin.scope.cwd {
			return web.ErrBrowserStaleCheckout
		}
	}
	if !origin.checkRoot || origin.memberGit.IsSome() {
		_, err := s.dirs.VerifySessionDirectory(ctx, origin.scope.cwd, origin.memberGit)
		return err
	}
	return nil
}

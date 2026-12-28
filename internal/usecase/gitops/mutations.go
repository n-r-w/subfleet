package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// localUpstreamRemote is Git's marker for tracking another branch in the same repository.
const localUpstreamRemote = "."

// Stage adds the selected paths or the whole checkout to the index.
func (s *Service) Stage(ctx context.Context, cmd web.GitStageCommand) error {
	return s.mutatePaths(ctx, cmd.TaskID, cmd.SessionID, cmd.Root, cmd.Paths, cmd.All, s.git.Stage)
}

// Unstage removes selected changes from the index without modifying working files.
func (s *Service) Unstage(ctx context.Context, cmd web.GitUnstageCommand) error {
	return s.mutatePaths(ctx, cmd.TaskID, cmd.SessionID, cmd.Root, cmd.Paths, cmd.All, s.git.Unstage)
}

// Discard restores tracked working files from the index without removing untracked files.
func (s *Service) Discard(ctx context.Context, cmd web.GitDiscardCommand) error {
	return s.mutatePaths(ctx, cmd.TaskID, cmd.SessionID, cmd.Root, cmd.Paths, cmd.All, s.git.DiscardTracked)
}

// mutatePaths runs an index or tracked working-tree mutation on the authorized checkout.
func (s *Service) mutatePaths(
	ctx context.Context, taskID string, sessionID mo.Option[string], root string, paths []string, all bool,
	run func(context.Context, string, []string, bool) error,
) error {
	_, err := mutate(ctx, s, taskID, sessionID, root, func(root string) (struct{}, error) {
		return struct{}{}, run(ctx, root, paths, all)
	})
	return err
}

// DeleteUntracked removes the confirmed untracked leaf paths.
func (s *Service) DeleteUntracked(
	ctx context.Context,
	cmd web.GitDeleteUntrackedCommand,
) (gitops.DeleteUntrackedResult, error) {
	return mutate(ctx, s, cmd.TaskID, cmd.SessionID, cmd.Root, func(root string) (gitops.DeleteUntrackedResult, error) {
		paths, err := s.git.DeleteUntracked(ctx, root, cmd.Paths)
		if err != nil && len(paths) > 0 {
			// Completed deletions still change the workspace when a later removal fails.
			s.live.NotifyWorkspaceChanged()
		}
		return gitops.DeleteUntrackedResult{DeletedPaths: paths}, err
	})
}

// Commit records the reviewed staged snapshot independently of any subsequent push outcome.
func (s *Service) Commit(ctx context.Context, cmd web.GitCommitCommand) (gitops.CommitResult, error) {
	auth, err := s.authorizer.AuthorizeCheckout(ctx, cmd.TaskID, cmd.SessionID, cmd.Root)
	if err != nil {
		return gitops.CommitResult{}, err
	}
	unlock := s.lockCheckout(auth.Root)
	defer unlock()

	message := strings.TrimSpace(cmd.Message)
	if message == "" {
		return gitops.CommitResult{}, fmt.Errorf("commit message must not be empty: %w", workspace.ErrInvalidRequest)
	}
	state, err := s.inspectCheckout(ctx, auth)
	if err != nil {
		return gitops.CommitResult{}, err
	}
	if guardErr := checkCommitState(cmd, state); guardErr != nil {
		return gitops.CommitResult{}, guardErr
	}

	// Resolve the push destination before consuming the staged changes.
	var params PushParams
	if cmd.Push {
		params, err = commitPushParams(auth.Root, cmd, state)
		if err != nil {
			return gitops.CommitResult{}, err
		}
	}
	oid, shortOID, err := s.git.Commit(ctx, auth.Root, message)
	if err != nil {
		return gitops.CommitResult{}, err
	}
	s.live.NotifyWorkspaceChanged()
	result := gitops.CommitResult{
		Committed: true, CommitOID: oid, ShortOID: shortOID, PushSucceeded: mo.None[bool](),
		PushError: mo.None[string](), PushErrorKind: mo.None[gitops.PushErrorKind](),
	}
	if cmd.Push {
		pushResult, pushErr := s.git.Push(ctx, params)
		result.PushSucceeded = mo.Some(pushErr == nil)
		if pushErr != nil {
			result.PushError = mo.Some(pushErr.Error())
			result.PushErrorKind = mo.Some(pushResult.ErrorKind.OrElse(gitops.PushErrorUnknown))
		} else {
			s.live.NotifyWorkspaceChanged()
		}
	}
	return result, nil
}

// checkCommitState rejects a conflict or a change to the reviewed branch or staged snapshot.
func checkCommitState(cmd web.GitCommitCommand, state gitops.CheckoutState) error {
	switch {
	case state.HasConflicts:
		return gitops.ErrUnresolvedConflicts
	case cmd.ExpectedBranch.IsSome() && cmd.ExpectedBranch != state.Branch:
		return gitops.ErrBranchChanged
	case cmd.ExpectedIndexHash != state.IndexHash:
		return gitops.ErrStaleIndex
	case state.IndexHash == "":
		return gitops.ErrNothingStaged
	default:
		return nil
	}
}

// commitPushParams binds a follow-up push from an attached branch to an explicit destination or the current upstream.
func commitPushParams(root string, cmd web.GitCommitCommand, state gitops.CheckoutState) (PushParams, error) {
	if state.Detached {
		return PushParams{}, gitops.ErrDetachedHead
	}
	remote := cmd.Remote.OrEmpty()
	destination := cmd.DestinationBranch.OrEmpty()
	if !cmd.SetUpstream {
		if cmd.Remote.IsNone() {
			remote = state.UpstreamRemote.OrEmpty()
		}
		if cmd.DestinationBranch.IsNone() && remote == state.UpstreamRemote.OrEmpty() {
			destination = state.UpstreamBranch.OrEmpty()
		}
	}
	params := PushParams{
		Root: root, Remote: remote, DestinationBranch: destination, SetUpstream: cmd.SetUpstream,
		ForceWithLease: false, ExpectedUpstreamOID: mo.None[string](),
	}
	return params, validatePush(params)
}

// Push sends the current branch's HEAD to the reviewed destination without changing the staged index.
func (s *Service) Push(ctx context.Context, cmd web.GitPushCommand) (gitops.PushResult, error) {
	return mutate(ctx, s, cmd.TaskID, cmd.SessionID, cmd.Root, func(root string) (gitops.PushResult, error) {
		params := PushParams{
			Root: root, Remote: cmd.Remote, DestinationBranch: cmd.DestinationBranch, SetUpstream: cmd.SetUpstream,
			ForceWithLease: cmd.ForceWithLease, ExpectedUpstreamOID: cmd.ExpectedUpstreamOID,
		}
		if err := validatePush(params); err != nil {
			return gitops.PushResult{}, err
		}
		state, err := s.git.InspectState(ctx, root, mo.None[string](), mo.None[string]())
		if err != nil {
			return gitops.PushResult{}, err
		}
		switch {
		case state.Detached:
			return gitops.PushResult{}, gitops.ErrDetachedHead
		case state.Unborn:
			return gitops.PushResult{}, gitops.ErrUnbornBranch
		}
		return s.git.Push(ctx, params)
	})
}

// validatePush prevents an implicit destination or an unguarded lease push.
func validatePush(params PushParams) error {
	switch {
	case strings.TrimSpace(params.Remote) == "" || params.Remote == localUpstreamRemote:
		return gitops.ErrNoRemote
	case strings.TrimSpace(params.DestinationBranch) == "":
		return fmt.Errorf("push destination branch is required: %w", gitops.ErrInvalidRef)
	case params.ForceWithLease && strings.TrimSpace(params.ExpectedUpstreamOID.OrEmpty()) == "":
		return fmt.Errorf("force push with lease requires an expected upstream commit: %w", gitops.ErrInvalidRef)
	default:
		return nil
	}
}

// Fetch updates tracking refs without integrating the fetched commits.
func (s *Service) Fetch(ctx context.Context, cmd web.GitFetchCommand) (gitops.FetchResult, error) {
	return mutate(ctx, s, cmd.TaskID, cmd.SessionID, cmd.Root, func(root string) (gitops.FetchResult, error) {
		if remote, explicit := cmd.Remote.Get(); explicit && strings.TrimSpace(remote) == "" {
			return gitops.FetchResult{}, gitops.ErrNoRemote
		}
		return s.git.Fetch(ctx, root, cmd.Remote)
	})
}

// Pull updates the checked-out branch by fast-forward only.
func (s *Service) Pull(ctx context.Context, cmd web.GitPullCommand) (gitops.PullResult, error) {
	return mutate(ctx, s, cmd.TaskID, cmd.SessionID, cmd.Root, func(root string) (gitops.PullResult, error) {
		return s.git.PullFFOnly(ctx, root)
	})
}

// Checkout switches to or creates the reviewed branch without discarding local changes.
func (s *Service) Checkout(ctx context.Context, cmd web.GitCheckoutCommand) (gitops.CheckoutResult, error) {
	return mutate(ctx, s, cmd.TaskID, cmd.SessionID, cmd.Root, func(root string) (gitops.CheckoutResult, error) {
		if strings.TrimSpace(cmd.Branch) == "" {
			return gitops.CheckoutResult{}, fmt.Errorf("checkout branch is required: %w", gitops.ErrInvalidRef)
		}
		return s.git.CheckoutBranch(ctx, root, cmd.Branch, cmd.Create)
	})
}

// mutate authorizes and serializes a single Git write, notifying only on success.
func mutate[T any](
	ctx context.Context,
	s *Service,
	taskID string,
	sessionID mo.Option[string],
	root string,
	run func(string) (T, error),
) (T, error) {
	auth, err := s.authorizer.AuthorizeCheckout(ctx, taskID, sessionID, root)
	if err != nil {
		var empty T
		return empty, err
	}
	unlock := s.lockCheckout(auth.Root)
	defer unlock()

	result, err := run(auth.Root)
	if err == nil {
		s.live.NotifyWorkspaceChanged()
	}
	return result, err
}

// inspectCheckout reads live Git state using the worktree's recorded comparison base.
func (s *Service) inspectCheckout(ctx context.Context, auth AuthorizedCheckout) (gitops.CheckoutState, error) {
	return s.git.InspectState(ctx, auth.Root, mo.None[string](), auth.WorktreeBaseRef)
}

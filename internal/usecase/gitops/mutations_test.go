//go:build !integration

package gitops

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// TestPathMutations verifies canonical-root execution, exact inputs, and refresh after success.
func TestPathMutations(t *testing.T) {
	t.Parallel()

	for _, operation := range []string{"stage", "unstage", "discard", "delete"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()

			// Arrange authorization and the selected checkout paths.
			f := setup(t)
			paths := []string{"file"}
			session := mo.Some("session")
			ctx := t.Context()
			authorized := f.auth.EXPECT().
				AuthorizeCheckout(ctx, taskAuthorization(taskID, session, root)).
				Return(checkoutBinding(), nil)
			changed := f.live.EXPECT().NotifyGitChanged(canonicalRoot)

			// Act on each distinct path mutation.
			var err error
			switch operation {
			case "stage":
				gomock.InOrder(authorized, f.git.EXPECT().Stage(ctx, canonicalRoot, paths, false).Return(nil), changed)
				err = f.s.Stage(
					ctx,
					web.GitPathSelectionCommand{
						Checkout: taskCheckout(taskID, session, root),
						Paths:    paths,
						All:      false,
					},
				)
			case "unstage":
				gomock.InOrder(authorized, f.git.EXPECT().Unstage(ctx, canonicalRoot, nil, true).Return(nil), changed)
				err = f.s.Unstage(
					ctx,
					web.GitPathSelectionCommand{
						Checkout: taskCheckout(taskID, session, root),
						Paths:    nil,
						All:      true,
					},
				)
			case "discard":
				gomock.InOrder(
					authorized,
					f.git.EXPECT().DiscardTracked(ctx, canonicalRoot, paths, false).Return(nil),
					changed,
				)
				err = f.s.Discard(
					ctx,
					web.GitPathSelectionCommand{
						Checkout: taskCheckout(taskID, session, root),
						Paths:    paths,
						All:      false,
					},
				)
			case "delete":
				gomock.InOrder(
					authorized,
					f.git.EXPECT().DeleteUntracked(ctx, canonicalRoot, paths).Return(paths, nil),
					changed,
				)
				var result gitops.DeleteUntrackedResult
				result, err = f.s.DeleteUntracked(ctx, web.GitDeleteUntrackedCommand{
					Checkout: taskCheckout(taskID, session, root),
					Paths:    paths,
				})
				// Assert the returned list contains the actual deleted leaves.
				assert.Equal(t, paths, result.DeletedPaths)
			}

			// Assert the mutation succeeded.
			require.NoError(t, err)
		})
	}
}

// TestDeleteUntrackedPartialFailure refreshes workspaces after a batch removes only some confirmed files.
func TestDeleteUntrackedPartialFailure(t *testing.T) {
	t.Parallel()

	// Arrange deletion of the first leaf followed by a filesystem failure on the second.
	f := setup(t)
	ctx := t.Context()
	authorized := expectAuthorization(t, f)
	paths := []string{"first", "second"}
	failure := errors.New("second file could not be removed")
	deleted := f.git.EXPECT().DeleteUntracked(ctx, canonicalRoot, paths).After(authorized).
		Return(paths[:1], failure)
	f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(deleted)

	// Act by deleting the confirmed leaves.
	got, err := f.s.DeleteUntracked(ctx, web.GitDeleteUntrackedCommand{
		Checkout: taskCheckout(taskID, mo.None[string](), root),
		Paths:    paths,
	})

	// Assert the caller sees both the original failure and the already-applied deletion.
	require.ErrorIs(t, err, failure)
	assert.Equal(t, paths[:1], got.DeletedPaths)
}

// TestUnauthorizedAndFailedMutations distinguishes authorization and executor failures from state changes.
func TestUnauthorizedAndFailedMutations(t *testing.T) {
	t.Parallel()

	for _, authorized := range []bool{false, true} {
		name := "denied"
		if authorized {
			name = "executor-failed"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange the sole failure; neither path may notify a workspace change.
			f := setup(t)
			failure := errors.New("operation failed")
			cmd := web.GitPathSelectionCommand{
				Checkout: taskCheckout(taskID, mo.None[string](), root),
				Paths:    nil,
				All:      true,
			}
			if authorized {
				expectAuthorization(t, f)
				f.git.EXPECT().Stage(t.Context(), canonicalRoot, nil, true).Return(failure)
			} else {
				f.auth.EXPECT().
					AuthorizeCheckout(t.Context(), taskAuthorization(taskID, cmd.Checkout.Review.SessionID, root)).
					Return(AuthorizedCheckout{}, failure)
			}

			// Act by attempting a stage.
			err := f.s.Stage(t.Context(), cmd)

			// Assert the original error survives.
			require.ErrorIs(t, err, failure)
		})
	}
}

func commitCommand() web.GitCommitCommand {
	return web.GitCommitCommand{
		Checkout:          taskCheckout(taskID, mo.None[string](), root),
		Message:           "  Keep staged edits \n",
		ExpectedBranch:    mo.Some(sourceBranch),
		ExpectedIndexHash: indexHash,
		Push:              false,
		Remote:            mo.None[string](),
		DestinationBranch: mo.None[string](),
		SetUpstream:       false,
	}
}

// TestCommitGuards requires complete inspection and a matching, conflict-free staged snapshot.
func TestCommitGuards(t *testing.T) {
	t.Parallel()

	cases := []string{
		"message",
		"conflict",
		"invalid-path",
		"branch",
		"index",
		"missing-index-hash",
		"empty",
		"unconfirmed-publication",
		"detached-push",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange the command and one unsatisfied precondition.
			f := setup(t)
			auth := expectAuthorization(t, f)
			cmd, state := commitCommand(), checkoutState()
			var want error
			switch name {
			case "message":
				cmd.Message = " \n"
			case "conflict":
				state.HasConflicts, want = true, gitops.ErrUnresolvedConflicts
			case "branch":
				state.Branch, want = mo.None[string](), gitops.ErrBranchChanged
			case "index":
				state.IndexHash, want = "different-index", gitops.ErrStaleIndex
			case "missing-index-hash":
				cmd.ExpectedIndexHash, want = "", gitops.ErrStaleIndex
			case "empty":
				state.IndexHash, cmd.ExpectedIndexHash, want = "", "", gitops.ErrNothingStaged
			case "unconfirmed-publication":
				cmd.Push, cmd.SetUpstream, want = true, true, gitops.ErrNoRemote
			case "detached-push":
				state.Branch, state.Detached = mo.None[string](), true
				cmd.ExpectedBranch = mo.None[string]()
				cmd.Push, cmd.SetUpstream = true, true
				cmd.Remote, cmd.DestinationBranch = mo.Some(remote), mo.Some(sourceBranch)
				want = gitops.ErrDetachedHead
			}
			if name == "invalid-path" {
				want = gitops.ErrInvalidPath
				f.git.EXPECT().
					InspectState(t.Context(), canonicalRoot, mo.None[string](), checkoutBinding().WorktreeBaseRef).
					After(auth).
					Return(state, want)
			} else if name != "message" {
				expectState(t, f, state).After(auth)
			}

			// Act by attempting to commit.
			got, err := f.s.Commit(t.Context(), cmd)

			// Assert no commit or push was attempted and the precondition error is preserved.
			require.Error(t, err)
			if want != nil {
				require.ErrorIs(t, err, want)
			}
			assert.False(t, got.Committed)
		})
	}
}

// TestCommitAndPushOutcomes distinguishes local-only success, successful publish, and partial success.
func TestCommitAndPushOutcomes(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"local", "publish", "transport-error", "unclassified-error", "commit-error"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange live staged changes and the ordered commit/push outcomes.
			f := setup(t)
			cmd := commitCommand()
			cmd.Push = name != "local"
			cmd.SetUpstream = name == "publish"
			if cmd.SetUpstream {
				cmd.Remote, cmd.DestinationBranch = mo.Some(remote), mo.Some(sourceBranch)
			}
			ctx := t.Context()
			authorized := expectAuthorization(t, f)
			observed := expectState(t, f, checkoutState()).After(authorized)
			failure := errors.New("original CLI diagnostic")
			commit := f.git.EXPECT().Commit(ctx, canonicalRoot, "Keep staged edits").After(observed)
			if name == "commit-error" {
				commit.Return("", "", failure)
			} else {
				commit.Return("commit-oid", "short", nil)
				changed := f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(commit)
				if cmd.Push {
					params := PushParams{
						Root:                canonicalRoot,
						Remote:              remote,
						DestinationBranch:   sourceBranch,
						SetUpstream:         cmd.SetUpstream,
						ForceWithLease:      false,
						ExpectedUpstreamOID: mo.None[string](),
					}
					push := f.git.EXPECT().Push(ctx, params).After(changed)
					switch name {
					case "transport-error":
						push.Return(gitops.PushResult{
							Remote:            remote,
							DestinationBranch: sourceBranch,
							SetUpstream:       false,
							ErrorKind:         mo.Some(gitops.PushErrorTransport),
						}, failure)
					case "unclassified-error":
						push.Return(gitops.PushResult{}, failure)
					default:
						pushed := push.Return(gitops.PushResult{
							Remote:            remote,
							DestinationBranch: sourceBranch,
							SetUpstream:       true,
							ErrorKind:         mo.None[gitops.PushErrorKind](),
						}, nil)
						f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(pushed)
					}
				}
			}

			// Act by submitting the commit command.
			got, err := f.s.Commit(ctx, cmd)

			// Assert that successful local work is never hidden by a push failure.
			if name == "commit-error" {
				require.ErrorIs(t, err, failure)
				assert.False(t, got.Committed)
				return
			}
			require.NoError(t, err)
			assert.True(t, got.Committed)
			assert.Equal(t, "commit-oid", got.CommitOID)
			assert.Equal(t, "short", got.ShortOID)
			switch name {
			case "local":
				assert.Equal(t, mo.None[bool](), got.PushSucceeded)
			case "publish":
				assert.Equal(t, mo.Some(true), got.PushSucceeded)
			default:
				want := gitops.PushErrorTransport
				if name == "unclassified-error" {
					want = gitops.PushErrorUnknown
				}
				assert.Equal(t, mo.Some(false), got.PushSucceeded)
				assert.Equal(t, mo.Some(failure.Error()), got.PushError)
				assert.Equal(t, mo.Some(want), got.PushErrorKind)
			}
		})
	}
}

// TestPush pins explicit destinations and leases and never retries a rejected lease as an unguarded push.
func TestPush(t *testing.T) {
	t.Parallel()

	cases := []string{"ordinary", "publish", "lease-rejected", "missing-lease", "missing-remote", "missing-destination"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange the reviewed push destination and lease, if required.
			f := setup(t)
			auth := expectAuthorization(t, f)
			cmd := web.GitPushCommand{
				Checkout:            taskCheckout(taskID, mo.None[string](), root),
				Remote:              remote,
				DestinationBranch:   sourceBranch,
				SetUpstream:         name == "publish",
				ForceWithLease:      false,
				ExpectedUpstreamOID: mo.None[string](),
			}
			want := gitops.PushResult{
				Remote:            remote,
				DestinationBranch: sourceBranch,
				SetUpstream:       cmd.SetUpstream,
				ErrorKind:         mo.None[gitops.PushErrorKind](),
			}
			var wantErr error
			switch name {
			case "missing-remote":
				cmd.Remote, wantErr = "", gitops.ErrNoRemote
			case "missing-destination":
				cmd.DestinationBranch, wantErr = "", gitops.ErrInvalidRef
			case "missing-lease":
				cmd.ForceWithLease, wantErr = true, gitops.ErrInvalidRef
			case "lease-rejected":
				cmd.ForceWithLease, cmd.ExpectedUpstreamOID = true, mo.Some("lease-oid")
				want.ErrorKind, wantErr = mo.Some(gitops.PushErrorRejected), gitops.ErrLeaseRejected
			}
			if wantErr == nil || name == "lease-rejected" {
				params := PushParams{
					Root:                canonicalRoot,
					Remote:              cmd.Remote,
					DestinationBranch:   cmd.DestinationBranch,
					SetUpstream:         cmd.SetUpstream,
					ForceWithLease:      cmd.ForceWithLease,
					ExpectedUpstreamOID: cmd.ExpectedUpstreamOID,
				}
				observed := f.git.EXPECT().
					InspectState(t.Context(), canonicalRoot, mo.None[string](), mo.None[string]()).
					After(auth).Return(checkoutState(), nil)
				pushed := f.git.EXPECT().Push(t.Context(), params).After(observed).Return(want, wantErr)
				if wantErr == nil {
					f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(pushed)
				}
			}

			// Act by invoking push directly.
			got, err := f.s.Push(t.Context(), cmd)

			// Assert the outcome and any original rejection.
			if wantErr != nil {
				require.ErrorIs(t, err, wantErr)
			} else {
				require.NoError(t, err)
			}
			if wantErr == nil || name == "lease-rejected" {
				assert.Equal(t, want, got)
			}
		})
	}
}

// TestPushRequiresAttachedCommit rejects checkout states that cannot publish a local branch.
func TestPushRequiresAttachedCommit(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name             string
		detached, unborn bool
		want             error
	}{
		{name: "detached", detached: true, unborn: false, want: gitops.ErrDetachedHead},
		{name: "unborn", detached: false, unborn: true, want: gitops.ErrUnbornBranch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange an explicit destination and an unpublishable live checkout.
			f := setup(t)
			ctx := t.Context()
			auth := expectAuthorization(t, f)
			state := checkoutState()
			state.Detached, state.Unborn = tc.detached, tc.unborn
			if tc.detached {
				state.Branch = mo.None[string]()
			} else {
				state.HeadOID = ""
			}
			f.git.EXPECT().InspectState(ctx, canonicalRoot, mo.None[string](), mo.None[string]()).
				After(auth).Return(state, nil)
			cmd := web.GitPushCommand{
				Checkout:            taskCheckout(taskID, mo.None[string](), root),
				Remote:              remote,
				DestinationBranch:   sourceBranch,
				SetUpstream:         true,
				ForceWithLease:      false,
				ExpectedUpstreamOID: mo.None[string](),
			}

			// Act by invoking push directly.
			_, err := f.s.Push(ctx, cmd)

			// Assert the checkout error is returned without attempting a push.
			require.ErrorIs(t, err, tc.want)
		})
	}
}

// TestRemoteAndBranchMutations covers default or selected fetch, fast-forward pull, and non-forcing checkout.
func TestRemoteAndBranchMutations(t *testing.T) {
	t.Parallel()

	cases := []string{
		"fetch", "fetch-default", "fetch-empty", "pull", "pull-diverged", "switch", "create", "checkout-empty",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange checkout authorization and the applicable command.
			f := setup(t)
			auth := expectAuthorization(t, f)
			ctx, session := t.Context(), mo.None[string]()
			var err, wantErr error

			// Act by refreshing one remote, fast-forwarding, or selecting the reviewed branch.
			switch name {
			case "fetch", "fetch-default", "fetch-empty":
				selected := mo.Some(remote)
				if name == "fetch-default" {
					selected = mo.None[string]()
				}
				if name == "fetch-empty" {
					selected, wantErr = mo.Some(" "), gitops.ErrNoRemote
				}
				if wantErr == nil {
					call := f.git.EXPECT().
						Fetch(ctx, canonicalRoot, selected).
						After(auth).
						Return(gitops.FetchResult{Remote: remote}, nil)
					f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(call)
				}
				var got gitops.FetchResult
				got, err = f.s.Fetch(
					ctx,
					web.GitFetchCommand{
						Checkout: taskCheckout(taskID, session, root),
						Remote:   selected,
					},
				)
				// Assert the refreshed remote on success.
				if wantErr == nil {
					assert.Equal(t, remote, got.Remote)
				}
			case "pull", "pull-diverged":
				want := gitops.PullResult{
					PreviousHeadOID: "old",
					HeadOID:         "new",
				}
				if name == "pull-diverged" {
					want, wantErr = gitops.PullResult{}, gitops.ErrDiverged
				}
				call := f.git.EXPECT().PullFFOnly(ctx, canonicalRoot).After(auth).Return(want, wantErr)
				if wantErr == nil {
					f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(call)
				}
				var got gitops.PullResult
				got, err = f.s.Pull(ctx, web.GitPullCommand{
					Checkout: taskCheckout(taskID, session, root),
				})
				// Assert the fast-forward result, or no change on divergence.
				assert.Equal(t, want, got)
			default:
				branch, create := targetBranch, name == "create"
				if name == "checkout-empty" {
					branch, wantErr = " ", gitops.ErrInvalidRef
				}
				want := gitops.CheckoutResult{
					Branch:  branch,
					Created: create,
				}
				if wantErr == nil {
					call := f.git.EXPECT().
						CheckoutBranch(ctx, canonicalRoot, branch, create).
						After(auth).
						Return(want, nil)
					f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(call)
				}
				var got gitops.CheckoutResult
				got, err = f.s.Checkout(ctx, web.GitCheckoutCommand{
					Checkout: taskCheckout(taskID, session, root),
					Branch:   branch,
					Create:   create,
				})
				// Assert the branch selected on success.
				if wantErr == nil {
					assert.Equal(t, want, got)
				}
			}

			// Assert validation and Git diagnostics reach the caller unaltered.
			if wantErr != nil {
				require.ErrorIs(t, err, wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

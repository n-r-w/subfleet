package gitops

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	gituc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// Push sends HEAD to a configured remote and a single explicit destination ref.
func (s *Service) Push(ctx context.Context, params gituc.PushParams) (gitops.PushResult, error) {
	result := gitops.PushResult{
		Remote:            params.Remote,
		DestinationBranch: params.DestinationBranch,
		SetUpstream:       false,
		ErrorKind:         mo.None[gitops.PushErrorKind](),
	}
	if err := s.validateBranch(ctx, params.DestinationBranch); err != nil {
		return result, err
	}
	if _, err := s.RemoteURL(ctx, params.Root, params.Remote); err != nil {
		return result, err
	}
	args, err := pushArgs(params)
	if err != nil {
		return result, err
	}
	var status bytes.Buffer
	if err = run(ctx, params.Root, write, nil, &status, args...); err != nil {
		result.ErrorKind, err = classifyPush(status.String(), err)
		return result, err
	}
	result.SetUpstream = params.SetUpstream && !params.ForceWithLease
	return result, nil
}

// pushArgs builds exactly one refspec and never falls back to an unconditional force update.
func pushArgs(params gituc.PushParams) ([]string, error) {
	const push, porcelain, upstream, lease = "push", "--porcelain", "--set-upstream", "--force-with-lease="
	ref := heads + params.DestinationBranch
	args := []string{push, porcelain}
	switch {
	case params.ForceWithLease:
		expected := params.ExpectedUpstreamOID.OrEmpty()
		if !fullOID(expected) {
			return nil, gitops.ErrInvalidRef
		}
		args = append(args, lease+ref+":"+expected)
	case params.SetUpstream:
		args = append(args, upstream)
	}
	return append(args, endOptions, params.Remote, head+":"+ref), nil
}

// fullOID recognizes complete SHA-1 or SHA-256 object IDs, not symbolic revisions.
func fullOID(oid string) bool {
	const sha1Hex, sha256Hex = 40, 64
	if len(oid) != sha1Hex && len(oid) != sha256Hex {
		return false
	}
	_, err := hex.DecodeString(oid)
	return err == nil
}

// classifyPush uses machine-readable push status before considering transport diagnostics on stderr.
func classifyPush(status string, err error) (mo.Option[gitops.PushErrorKind], error) {
	const stale, nonFast, fetchFirst, refRejected = "(stale info)", "(non-fast-forward)", "(fetch first)", "!\t"
	switch {
	case strings.Contains(status, stale):
		return mo.Some(gitops.PushErrorRejected), errors.Join(gitops.ErrLeaseRejected, err)
	case strings.Contains(status, nonFast) || strings.Contains(status, fetchFirst):
		return mo.Some(gitops.PushErrorNonFastForward), err
	case strings.Contains(status, refRejected):
		return mo.Some(gitops.PushErrorRejected), err
	case transportFailure(err):
		return mo.Some(gitops.PushErrorTransport), err
	default:
		return mo.Some(gitops.PushErrorUnknown), err
	}
}

// transportFailure recognizes Git, SSH and HTTP diagnostics emitted when the remote cannot be used.
func transportFailure(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	diagnostic := strings.ToLower(err.Error())
	return slices.ContainsFunc([]string{
		"could not read from remote repository", "does not appear to be a git repository",
		"unable to access", "could not resolve", "connection refused", "connection reset",
		"remote end hung up", "authentication failed", "unexpected disconnect", "failed to connect",
	}, func(fragment string) bool { return strings.Contains(diagnostic, fragment) })
}

// Fetch refreshes the selected or preferred configured remote without integrating it.
func (s *Service) Fetch(ctx context.Context, root string, remote mo.Option[string]) (gitops.FetchResult, error) {
	name := remote.OrEmpty()
	if name == "" {
		refs, err := s.worktrees.ObserveRefs(ctx, root)
		if err != nil {
			return gitops.FetchResult{}, err
		}
		name = refs.DefaultRemote.OrEmpty()
	}
	if _, err := s.RemoteURL(ctx, root, name); err != nil {
		return gitops.FetchResult{}, err
	}
	if err := s.worktrees.FetchRemote(ctx, root, name); err != nil {
		// The worktree adapter already includes captured stderr in the cause.
		return gitops.FetchResult{}, &gitops.CommandError{
			Cause:  err,
			Stderr: "",
		}
	}
	return gitops.FetchResult{Remote: name}, nil
}

// PullFFOnly requests a fast-forward with autostash disabled, even when enabled in Git configuration.
func (s *Service) PullFFOnly(ctx context.Context, root string) (gitops.PullResult, error) {
	before, err := s.ResolveRefOID(ctx, root, head)
	if err != nil {
		return gitops.PullResult{}, err
	}
	const pull, ffOnly, noAutostash = "pull", "--ff-only", "--no-autostash"
	err = run(ctx, root, write, nil, io.Discard, pull, ffOnly, noAutostash)
	if err != nil {
		const divergent = "Not possible to fast-forward"
		if strings.Contains(err.Error(), divergent) {
			err = errors.Join(gitops.ErrDiverged, err)
		}
		return gitops.PullResult{}, checkoutFailure(err)
	}
	after, err := s.ResolveRefOID(ctx, root, head)
	return gitops.PullResult{
		PreviousHeadOID: before,
		HeadOID:         after,
	}, err
}

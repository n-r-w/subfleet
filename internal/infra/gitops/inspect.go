package gitops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
)

// Revision syntax shared by the read-only history operations.
const (
	twoDots   = ".."
	threeDots = "..."
	gitFatal  = 128
)

// InspectState keeps status and the index independent of errors in comparison history.
func (s *Service) InspectState(
	ctx context.Context, root string, requestedBase, worktreeBase mo.Option[string],
) (gitops.CheckoutState, error) {
	index, observed, err := readTrackedStatus(ctx, root)
	if err != nil {
		return gitops.CheckoutState{}, err
	}
	hash, err := indexHash(ctx, root, index, observed)
	if err != nil {
		return gitops.CheckoutState{}, err
	}
	var state gitops.CheckoutState
	state.HeadOID, state.Branch = observed.oid, observed.branch
	state.Detached, state.Unborn = observed.detached, observed.unborn
	state.HasConflicts, state.ConflictFiles = len(index.conflicts) != 0, index.conflicts
	state.IndexHash = hash
	refs, err := s.worktrees.ObserveRefs(ctx, root)
	if err == nil {
		err = s.applyRefs(ctx, root, &state, refs, requestedBase, worktreeBase)
	}
	if ctx.Err() != nil {
		return gitops.CheckoutState{}, errors.Join(ctx.Err(), err)
	}
	if err != nil {
		state.HistoryError = mo.Some(err.Error())
	}
	return state, nil
}

// applyRefs projects choices, the current upstream, and the effective base from the shared observation.
func (s *Service) applyRefs(
	ctx context.Context, root string, state *gitops.CheckoutState, refs gitworktree.RefObservation,
	requestedBase, worktreeBase mo.Option[string],
) error {
	state.Remote, state.Remotes = refs.DefaultRemote, refs.Remotes
	var current workspace.GitRef
	for i := range refs.Local {
		ref := &refs.Local[i]
		state.LocalBranches = append(state.LocalBranches, ref.LocalBranch)
		state.CompareRefs = append(state.CompareRefs, ref.Ref)
		if ref.LocalBranch == state.Branch.OrEmpty() {
			current = *ref
		}
	}
	for i := range refs.Remote {
		state.CompareRefs = append(state.CompareRefs, refs.Remote[i].Ref)
	}
	baseErr := s.applyBase(ctx, root, state, refs, requestedBase, worktreeBase)
	return errors.Join(baseErr, s.applyUpstream(ctx, root, state, current, refs.Tracking[current.Ref]))
}

// applyBase orders the requested base, recorded worktree base, authoritative default and local fallback.
func (s *Service) applyBase(
	ctx context.Context, root string, state *gitops.CheckoutState, refs gitworktree.RefObservation,
	requestedBase, worktreeBase mo.Option[string],
) error {
	var first mo.Option[string]
	if len(refs.Local) > 0 {
		first = mo.Some(refs.Local[0].Ref)
	}
	managed, worktreeErr := s.validBase(ctx, root, worktreeBase)
	requested, requestErr := s.validBase(ctx, root, requestedBase)
	input := gitops.ComparisonBaseInput{
		CurrentBranch:    state.Branch,
		Detached:         state.Detached,
		WorktreeBase:     managed,
		RequestedBase:    requested,
		LocalDefaultRef:  refs.LocalDefaultRef,
		RemoteDefaultRef: refs.RemoteDefaultRef,
		FirstLocalRef:    first,
	}
	resolved := input.ResolveComparisonBase()
	state.DefaultBaseRef, state.BaseRef = resolved.DefaultBaseRef, resolved.BaseRef
	return errors.Join(worktreeErr, requestErr)
}

// validBase silently drops a stale saved or requested ref, but preserves an observation failure.
func (s *Service) validBase(ctx context.Context, root string, ref mo.Option[string]) (mo.Option[string], error) {
	name := ref.OrEmpty()
	if name == "" {
		return mo.None[string](), nil
	}
	_, err := s.worktrees.ResolveCommitOID(ctx, root, name)
	if exited(err, gitFatal) {
		return mo.None[string](), nil
	}
	return mo.TupleToOption(name, err == nil), err
}

// applyUpstream keeps missing tracking refs distinct from tracking state that Git cannot determine.
func (s *Service) applyUpstream(
	ctx context.Context,
	root string,
	state *gitops.CheckoutState,
	current workspace.GitRef,
	tracking gitworktree.TrackingRef,
) error {
	state.Upstream = current.Upstream
	state.UpstreamRemote = mo.EmptyableToOption(tracking.Remote)
	state.UpstreamBranch = mo.EmptyableToOption(tracking.Branch)
	if tracking.Ref == "" {
		return observeUnmappedUpstream(ctx, root, state)
	}
	if current.Ahead.IsNone() || current.Behind.IsNone() {
		state.UpstreamGone = true
		return nil
	}
	state.Ahead, state.Behind = current.Ahead.OrEmpty(), current.Behind.OrEmpty()
	oid, err := s.worktrees.ResolveCommitOID(ctx, root, tracking.Ref)
	if err != nil {
		state.UpstreamUnknown = true
		return err
	}
	state.UpstreamOID = mo.Some(oid)
	return nil
}

// observeUnmappedUpstream recognizes configured sources not covered by a local fetch refspec.
func observeUnmappedUpstream(ctx context.Context, root string, state *gitops.CheckoutState) error {
	branch, ok := state.Branch.Get()
	if !ok {
		return nil
	}
	const branchKey = "branch."
	merged, err := configValue(ctx, root, branchKey+branch+".merge")
	if err != nil || merged == "" {
		return err
	}
	remote, err := configValue(ctx, root, branchKey+branch+".remote")
	state.UpstreamUnknown = true
	state.UpstreamRemote = mo.EmptyableToOption(remote)
	target := strings.TrimPrefix(merged, heads)
	state.UpstreamBranch = mo.Some(target)
	if remote != "" && remote != "." {
		target = remote + "/" + target
	}
	state.Upstream = mo.Some(target)
	return err
}

// configValue reads one optional Git configuration value without parsing human-facing output.
func configValue(ctx context.Context, root, key string) (string, error) {
	const config, get = "config", "--get"
	raw, err := output(ctx, root, read, config, get, endOptions, key)
	if exited(err, 1) {
		return "", nil
	}
	return gitLine(raw), err
}

// ResolveRefOID resolves a revision to a full commit object ID.
func (s *Service) ResolveRefOID(ctx context.Context, root, ref string) (string, error) {
	oid, err := s.worktrees.ResolveCommitOID(ctx, root, ref)
	if ref == "" || exited(err, gitFatal) {
		err = errors.Join(gitops.ErrInvalidRef, err)
	}
	return oid, err
}

// RemoteURL reads the fetch URL for a configured remote.
func (*Service) RemoteURL(ctx context.Context, root, remote string) (string, error) {
	const remoteCommand, getURL = "remote", "get-url"
	if remote == "" {
		return "", gitops.ErrNoRemote
	}
	raw, err := output(ctx, root, read, remoteCommand, getURL, endOptions, remote)
	return gitLine(raw), err
}

// CommitCountBetween counts commits reachable from headOID but not baseOID.
func (*Service) CommitCountBetween(ctx context.Context, root, baseOID, headOID string) (int, error) {
	if !fullOID(baseOID) || !fullOID(headOID) {
		return 0, gitops.ErrInvalidRef
	}
	return countCommits(ctx, root, baseOID, headOID)
}

// IsAncestor reports whether ancestorOID is reachable from descendantOID in local Git history.
func (*Service) IsAncestor(ctx context.Context, root, ancestorOID, descendantOID string) (bool, error) {
	if !fullOID(ancestorOID) || !fullOID(descendantOID) {
		return false, nil
	}
	const mergeBase, isAncestor = "merge-base", "--is-ancestor"
	err := run(ctx, root, read, nil, io.Discard, mergeBase, isAncestor, ancestorOID, descendantOID)
	if err == nil {
		return true, nil
	}
	if exited(err, 1) || exited(err, gitFatal) {
		return false, nil
	}
	return false, err
}

// resolvePair pins both revisions before passing them to a range-accepting command.
func (s *Service) resolvePair(ctx context.Context, root, baseRef, headRef string) (base, tip string, err error) {
	base, err = s.ResolveRefOID(ctx, root, baseRef)
	if err != nil {
		return "", "", err
	}
	tip, err = s.ResolveRefOID(ctx, root, headRef)
	return base, tip, err
}

// unbornHEAD distinguishes a missing first commit from other failures resolving HEAD.
func unbornHEAD(ctx context.Context, root string) bool {
	const symbolicRef, showRef, verify, quiet = "symbolic-ref", "show-ref", "--verify", "--quiet"
	ref, err := output(ctx, root, read, symbolicRef, quiet, head)
	if err != nil || !strings.HasPrefix(ref, heads) {
		return false
	}
	_, err = output(ctx, root, read, showRef, verify, quiet, endOptions, gitLine(ref))
	return exited(err, 1)
}

// countCommits counts the two-dot range between vetted object IDs.
func countCommits(ctx context.Context, root, base, tip string) (int, error) {
	const revList, count = "rev-list", "--count"
	raw, err := output(ctx, root, read, revList, count, base+twoDots+tip, endOptions)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(gitLine(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid Git commit count: %w", err)
	}
	return n, nil
}

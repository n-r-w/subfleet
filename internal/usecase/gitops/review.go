package gitops

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Git branch namespaces keep local and remote-tracking revisions unambiguous.
const (
	headsPrefix    = "refs/heads/"
	trackingPrefix = "refs/remotes/"
)

// reviewPair binds hosting branch names to the local Git revisions used for comparison.
type reviewPair struct {
	// remote identifies the selected hosting remote, if any.
	remote string
	// source is the originating branch name understood by the hosting CLI.
	source string
	// target is the destination branch name understood by the hosting CLI.
	target string
	// sourceRef identifies the branch supplying the committed changes.
	sourceRef string
	// targetRef preserves the resolved comparison base, including its tracking remote.
	targetRef string
}

// selectReviewPair applies the same branch and remote selection rules to lookup, submission, and drafting.
func selectReviewPair(state gitops.CheckoutState, remote, source, target mo.Option[string]) reviewPair {
	upstream := state.UpstreamRemote.OrEmpty()
	if upstream == "" || upstream == localUpstreamRemote {
		upstream = state.Remote.OrEmpty()
	}
	selectedRemote := remote.OrElse(upstream)
	sourceName, sourceTracking := splitReviewRef(state, source.OrElse(branchRef(state.Branch.OrEmpty(), "")))
	rawTarget := target.OrElse(state.BaseRef.OrElse(state.DefaultBaseRef.OrEmpty()))
	targetName, targetTracking := splitReviewRef(state, rawTarget)
	// Round-trip a hosted branch name before accepting a remote-qualified shorthand.
	if target.IsSome() && !strings.HasPrefix(rawTarget, headsPrefix) &&
		!strings.HasPrefix(rawTarget, trackingPrefix) &&
		observedTrackingRef(state, selectedRemote, rawTarget) != "" {
		targetName, targetTracking = rawTarget, selectedRemote
	}
	// A recorded base supplies only the default branch name, not the hosted comparison ref.
	if target.IsNone() {
		targetTracking = ""
	}
	targetRef := branchRef(targetName, targetTracking)
	if target.IsNone() || (targetTracking == "" && !strings.HasPrefix(rawTarget, headsPrefix)) {
		if ref := observedTrackingRef(state, selectedRemote, targetName); ref != "" {
			targetRef = ref
		}
	}
	return reviewPair{
		remote:    selectedRemote,
		source:    sourceName,
		target:    targetName,
		sourceRef: branchRef(sourceName, sourceTracking),
		targetRef: targetRef,
	}
}

// sameBranch compares the hosting names, independent of how each ref was spelled.
func (p reviewPair) sameBranch() bool { return p.source != "" && p.source == p.target }

// splitReviewRef extracts a branch name and the remote qualifier, if present.
func splitReviewRef(state gitops.CheckoutState, ref string) (branch, remote string) {
	if name, local := strings.CutPrefix(ref, headsPrefix); local {
		return name, ""
	}
	short, tracking := strings.CutPrefix(ref, trackingPrefix)
	if !tracking && slices.Contains(state.LocalBranches, short) {
		return short, ""
	}
	// Remote names may themselves contain slashes; match the longest configured prefix.
	for _, candidate := range state.Remotes {
		if len(candidate) > len(remote) && strings.HasPrefix(short, candidate+"/") {
			remote = candidate
		}
	}
	if remote != "" {
		return strings.TrimPrefix(short, remote+"/"), remote
	}
	if tracking {
		// A recorded base may still name a tracking ref after its remote is removed.
		if qualifier, name, ok := strings.Cut(short, "/"); ok {
			return name, qualifier
		}
	}
	return ref, ""
}

// branchRef constructs a fully qualified local or remote-tracking branch revision.
func branchRef(name, remote string) string {
	if name == "" {
		return ""
	}
	if remote == "" {
		return headsPrefix + name
	}
	return trackingPrefix + remote + "/" + name
}

// observedTrackingRef finds an existing remote-tracking branch without treating missing refs as command failures.
func observedTrackingRef(state gitops.CheckoutState, remote, name string) string {
	if remote == "" || name == "" {
		return ""
	}
	full := branchRef(name, remote)
	if slices.Contains(state.CompareRefs, full) || slices.Contains(state.CompareRefs, remote+"/"+name) {
		return full
	}
	return ""
}

// ReviewStatus observes local readiness and checks hosting capabilities and existing requests for the pair.
func (s *Service) ReviewStatus(ctx context.Context, cmd web.GitReviewQuery) (gitops.ReviewStatus, error) {
	auth, err := s.authorizeCheckout(ctx, cmd.Checkout)
	if err != nil {
		return gitops.ReviewStatus{}, err
	}
	state, err := s.inspectCheckout(ctx, auth)
	if err != nil {
		return gitops.ReviewStatus{}, err
	}
	pair := selectReviewPair(state, cmd.Remote, cmd.Source, cmd.Target)
	result, err := s.reviewFacts(ctx, auth.Root, state, pair)
	if err != nil {
		return gitops.ReviewStatus{}, err
	}
	result.SourceBranches = slices.Clone(state.LocalBranches)
	result.TargetBranches = targetBranches(state, pair.remote)
	if pair.remote == "" {
		return result, nil
	}
	url, err := s.git.RemoteURL(ctx, auth.Root, pair.remote)
	if err != nil || url == "" {
		return result, err
	}
	hosted, err := s.reviews.InspectReview(ctx, ReviewInspectRequest{
		RemoteURL:    url,
		SourceBranch: pair.source,
		TargetBranch: pair.target,
		SourceTipOID: result.SourceTipOID,
	})
	result.Provider, result.Host, result.Repo = hosted.Provider, hosted.Host, hosted.Repo
	result.CLIName, result.CLIStatus, result.CLIReason = hosted.CLIName, hosted.CLIStatus, hosted.CLIReason
	result.LookupStatus, result.LookupError, result.Existing = hosted.LookupStatus, hosted.LookupError, hosted.Existing
	if err != nil {
		return result, err
	}
	if existing, ok := result.Existing.Get(); ok && existing.State == gitops.ReviewStateMerged {
		matched, matchErr := s.mergedReviewMatches(ctx, auth.Root, result, existing)
		if matchErr != nil {
			return result, matchErr
		}
		if !matched {
			result.Existing = mo.None[gitops.HostedReview]()
			result.LookupStatus = gitops.LookupNotFound
		}
	}
	return result, nil
}

// mergedReviewMatches verifies that a historical merged review still describes the local source tip.
func (s *Service) mergedReviewMatches(
	ctx context.Context,
	root string,
	status gitops.ReviewStatus,
	review gitops.HostedReview,
) (bool, error) {
	if status.SameBranch {
		return false, nil
	}
	sourceOID, hasSource := status.SourceTipOID.Get()
	headOID, hasHead := review.HeadOID.Get()
	if !hasSource || !hasHead {
		return false, nil
	}
	if strings.EqualFold(sourceOID, headOID) {
		return true, nil
	}
	if status.CommitCount == 0 {
		return false, nil
	}
	return s.git.IsAncestor(ctx, root, sourceOID, headOID)
}

// reviewFacts derives comparison and publication facts without contacting either host or remote.
func (s *Service) reviewFacts(
	ctx context.Context, root string, state gitops.CheckoutState, pair reviewPair,
) (gitops.ReviewStatus, error) {
	result := gitops.ReviewStatus{
		Provider:        gitops.ProviderNone,
		Host:            mo.None[string](),
		Repo:            mo.None[string](),
		Remote:          mo.EmptyableToOption(pair.remote),
		CLIName:         mo.None[string](),
		CLIStatus:       gitops.CLINoRemote,
		CLIReason:       mo.None[string](),
		SourceBranch:    pair.source,
		TargetBranch:    pair.target,
		SourceTipOID:    mo.None[string](),
		TargetTipOID:    mo.None[string](),
		SourcePublished: false,
		SourceAhead:     0,
		SourceBehind:    0,
		SameBranch:      pair.sameBranch(),
		CommitCount:     0,
		LookupStatus:    gitops.LookupUnavailable,
		LookupError:     mo.None[string](),
		Existing:        mo.None[gitops.HostedReview](),
		SourceBranches:  nil,
		TargetBranches:  nil,
	}
	unbornSource := state.Unborn && pair.sourceRef == branchRef(state.Branch.OrEmpty(), "")
	if pair.sourceRef != "" && !unbornSource {
		oid, err := s.git.ResolveRefOID(ctx, root, pair.sourceRef)
		if err != nil {
			return result, err
		}
		result.SourceTipOID = mo.EmptyableToOption(oid)
	}
	if pair.targetRef != "" {
		oid, err := s.git.ResolveRefOID(ctx, root, pair.targetRef)
		if err != nil {
			return result, err
		}
		result.TargetTipOID = mo.EmptyableToOption(oid)
	}
	if !result.SameBranch && result.SourceTipOID.IsSome() && result.TargetTipOID.IsSome() {
		count, err := s.git.CommitCountBetween(ctx, root, result.TargetTipOID.OrEmpty(), result.SourceTipOID.OrEmpty())
		if err != nil {
			return result, err
		}
		result.CommitCount = count
	}
	err := s.observePublication(ctx, root, state, pair, &result)
	return result, err
}

// observePublication measures divergence from the selected remote source, not a different branch's upstream.
func (s *Service) observePublication(
	ctx context.Context, root string, state gitops.CheckoutState, pair reviewPair, result *gitops.ReviewStatus,
) error {
	if pair.remote == "" || result.SourceTipOID.IsNone() {
		return nil
	}
	if pair.sourceRef == branchRef(state.Branch.OrEmpty(), "") && pair.remote == state.UpstreamRemote.OrEmpty() &&
		pair.source == state.UpstreamBranch.OrEmpty() && state.UpstreamOID.IsSome() &&
		!state.UpstreamGone && !state.UpstreamUnknown {
		result.SourcePublished, result.SourceAhead, result.SourceBehind = true, state.Ahead, state.Behind
		return nil
	}
	ref := observedTrackingRef(state, pair.remote, pair.source)
	if ref == "" {
		return nil
	}
	oid, err := s.git.ResolveRefOID(ctx, root, ref)
	if err != nil || oid == "" {
		return err
	}
	result.SourcePublished = true
	sourceOID := result.SourceTipOID.OrEmpty()
	if oid == sourceOID {
		return nil
	}
	result.SourceAhead, err = s.git.CommitCountBetween(ctx, root, oid, sourceOID)
	if err != nil {
		return err
	}
	result.SourceBehind, err = s.git.CommitCountBetween(ctx, root, sourceOID, oid)
	return err
}

// targetBranches lists selectable local branches and branches observed on the selected remote.
func targetBranches(state gitops.CheckoutState, remote string) []string {
	candidates := make(map[string]struct{}, len(state.LocalBranches)+len(state.CompareRefs))
	for _, branch := range state.LocalBranches {
		candidates[branch] = struct{}{}
	}
	for _, ref := range state.CompareRefs {
		name, qualifier := splitReviewRef(state, ref)
		if qualifier != "" && qualifier == remote {
			candidates[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(candidates))
}

// CreateReview submits only a distinct, reviewable branch pair whose source is published and synchronized.
func (s *Service) CreateReview(ctx context.Context, cmd web.GitCreateReviewCommand) (gitops.CreateReviewResult, error) {
	auth, err := s.authorizeCheckout(ctx, cmd.Checkout)
	if err != nil {
		return gitops.CreateReviewResult{}, err
	}
	title := strings.TrimSpace(cmd.Title)
	if title == "" {
		return gitops.CreateReviewResult{}, fmt.Errorf(
			"review title must not be empty: %w",
			workspace.ErrInvalidRequest,
		)
	}
	state, err := s.inspectCheckout(ctx, auth)
	if err != nil {
		return gitops.CreateReviewResult{}, err
	}
	pair := selectReviewPair(state, cmd.Remote, mo.Some(cmd.SourceBranch), mo.Some(cmd.TargetBranch))
	if guardErr := checkReviewPair(pair); guardErr != nil {
		return gitops.CreateReviewResult{}, guardErr
	}
	facts, err := s.reviewFacts(ctx, auth.Root, state, pair)
	if err != nil {
		return gitops.CreateReviewResult{}, err
	}
	if !facts.SourcePublished || facts.SourceAhead != 0 || facts.SourceBehind != 0 || facts.CommitCount == 0 {
		return gitops.CreateReviewResult{}, gitops.ErrReviewNotReady
	}
	url, err := s.git.RemoteURL(ctx, auth.Root, pair.remote)
	if err != nil {
		return gitops.CreateReviewResult{}, err
	}
	if url == "" {
		return gitops.CreateReviewResult{}, gitops.ErrNoRemote
	}
	result, err := s.reviews.CreateReview(ctx, ReviewCreateRequest{
		RemoteURL:    url,
		SourceBranch: pair.source,
		TargetBranch: pair.target,
		Title:        title,
		Description:  cmd.Description,
		Draft:        cmd.Draft,
	})
	if err == nil {
		s.live.NotifyGitChanged(auth.Root)
	}
	return result, err
}

// checkReviewPair requires two different branches for drafting or submitting a review.
func checkReviewPair(pair reviewPair) error {
	switch {
	case strings.TrimSpace(pair.source) == "" || strings.TrimSpace(pair.target) == "":
		return fmt.Errorf("source and target branches are required: %w", gitops.ErrInvalidRef)
	case pair.sameBranch():
		return gitops.ErrSameBranch
	default:
		return nil
	}
}

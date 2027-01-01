package web

import (
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// GitCheckoutTarget pairs a verified owner selector with the root observed by the caller.
type GitCheckoutTarget struct {
	Review ReviewTarget // Authorized task or project selection, resolved at operation time.
	Root   string       // Expected physical Git root, never used to discover a checkout.
}

// taskGitCheckoutTarget validates the task selector and Git precondition.
func taskGitCheckoutTarget(id string, session, path *string, root string) (GitCheckoutTarget, error) {
	target, err := taskReviewTarget(id, session, path)
	return gitCheckoutTarget(target, root, err)
}

// projectGitCheckoutTarget validates the project selector and Git precondition.
func projectGitCheckoutTarget(key string, worktree, path *string, root string) (GitCheckoutTarget, error) {
	target, err := projectReviewTarget(key, worktree, path)
	return gitCheckoutTarget(target, root, err)
}

// gitCheckoutTarget classifies malformed requests before Git dispatch.
func gitCheckoutTarget(target ReviewTarget, root string, err error) (GitCheckoutTarget, error) {
	if err != nil {
		return GitCheckoutTarget{}, fmt.Errorf("%w: %w", workspace.ErrInvalidRequest, err)
	}
	if strings.TrimSpace(root) == "" {
		return GitCheckoutTarget{}, fmt.Errorf("root must not be blank: %w", workspace.ErrInvalidRequest)
	}
	return GitCheckoutTarget{
		Review: target,
		Root:   root,
	}, nil
}

// GitPathSelectionCommand selects named paths or the whole checkout for a tracked path operation.
type GitPathSelectionCommand struct {
	Checkout GitCheckoutTarget // Validated owner and observed Git root.
	Paths    []string          // Checkout-relative paths selected for the operation.
	All      bool              // Apply to the whole selected checkout instead of named paths.
}

// GitDeleteUntrackedCommand identifies the checkout and inputs for deleting confirmed untracked files.
type GitDeleteUntrackedCommand struct {
	Checkout GitCheckoutTarget // Validated owner and observed Git root.
	Paths    []string          // Exact untracked leaf paths confirmed by the operator.
}

// GitCommitCommand identifies the checkout and inputs for committing staged changes with an optional follow-up push.
type GitCommitCommand struct {
	Checkout          GitCheckoutTarget // Validated owner and observed Git root.
	Message           string            // User-approved commit message.
	ExpectedBranch    mo.Option[string] // Reviewed branch, if specified.
	ExpectedIndexHash string            // Fingerprint of the reviewed staged snapshot.
	Push              bool              // Push only after the local commit succeeds.
	Remote            mo.Option[string] // Explicit remote for a follow-up push, if supplied.
	DestinationBranch mo.Option[string] // Explicit branch for a follow-up push, if supplied.
	SetUpstream       bool              // Establish upstream tracking on successful publication.
}

// GitPushCommand identifies the checkout and inputs for pushing HEAD to an explicit destination.
type GitPushCommand struct {
	Checkout            GitCheckoutTarget // Validated owner and observed Git root.
	Remote              string            // Configured destination remote.
	DestinationBranch   string            // Destination branch name on the remote.
	SetUpstream         bool              // Establish upstream tracking on successful publication.
	ForceWithLease      bool              // Allow a non-fast-forward push only with the supplied lease.
	ExpectedUpstreamOID mo.Option[string] // Previously reviewed destination tip, required for a lease push.
}

// GitFetchCommand identifies the checkout and inputs for refreshing remote refs without integrating changes.
type GitFetchCommand struct {
	Checkout GitCheckoutTarget // Validated owner and observed Git root.
	Remote   mo.Option[string] // Selected remote, absent to use the checkout default.
}

// GitPullCommand identifies the checkout and inputs for a fast-forward-only pull.
type GitPullCommand struct {
	Checkout GitCheckoutTarget // Validated owner and observed Git root.
}

// GitCheckoutCommand identifies the checkout and inputs for switching to or creating a local branch.
type GitCheckoutCommand struct {
	Checkout GitCheckoutTarget // Validated owner and observed Git root.
	Branch   string            // Local branch to select.
	Create   bool              // Create the branch before switching.
}

// GitReviewQuery identifies the checkout and inputs for inspecting hosted review readiness and existing reviews.
type GitReviewQuery struct {
	Checkout GitCheckoutTarget // Validated owner and observed Git root.
	Remote   mo.Option[string] // Selected remote, absent to use the checkout default.
	Source   mo.Option[string] // Selected source branch, if provided.
	Target   mo.Option[string] // Selected target branch, if provided.
}

// GitCreateReviewCommand identifies the checkout and inputs for submitting an explicitly approved hosted review.
type GitCreateReviewCommand struct {
	Checkout     GitCheckoutTarget // Validated owner and observed Git root.
	Remote       mo.Option[string] // Selected remote, absent to use the checkout default.
	SourceBranch string            // Selected branch supplying changes.
	TargetBranch string            // Selected branch that would receive changes.
	Title        string            // User-approved title.
	Description  string            // User-approved review body.
	Draft        bool              // Submit as a draft.
}

// GitDraftCommitCommand identifies the checkout and inputs for drafting a message from staged changes.
type GitDraftCommitCommand struct {
	Checkout          GitCheckoutTarget // Validated owner and observed Git root.
	ExpectedIndexHash string            // Fingerprint of the reviewed staged snapshot.
}

// GitDraftReviewCommand identifies the checkout and inputs for drafting review text for committed changes.
type GitDraftReviewCommand struct {
	Checkout     GitCheckoutTarget // Validated owner and observed Git root.
	Remote       mo.Option[string] // Selected remote, absent to use the checkout default.
	SourceBranch string            // Selected branch supplying changes.
	TargetBranch string            // Selected branch that would receive changes.
}

// Package gitops defines Git checkout state, operation outcomes, and writing preferences.
package gitops

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

// DiffLayer selects the baseline and scope of a single-file diff.
type DiffLayer string

// Diff layers cover local changes, a base comparison, and individual commits.
const (
	DiffLayerLocal     DiffLayer = "local"
	DiffLayerStaged    DiffLayer = "staged"
	DiffLayerUnstaged  DiffLayer = "unstaged"
	DiffLayerCommitted DiffLayer = "committed"
	DiffLayerCommit    DiffLayer = "commit"
)

// CheckoutState describes the current index, refs, and tracking status of a checkout.
type CheckoutState struct {
	HeadOID         string            // Current commit ID, empty before the first commit.
	Branch          mo.Option[string] // Checked-out local branch, absent on detached HEAD.
	Detached        bool              // HEAD is not attached to a branch.
	Unborn          bool              // HEAD points to a branch with no commits yet.
	IndexHash       string            // Fingerprint of the staged snapshot.
	Upstream        mo.Option[string] // Configured upstream ref.
	UpstreamRemote  mo.Option[string] // Remote supplying the upstream ref.
	UpstreamBranch  mo.Option[string] // Branch on the upstream remote.
	UpstreamOID     mo.Option[string] // Last locally observed upstream commit ID.
	UpstreamGone    bool              // The configured upstream ref is gone.
	UpstreamUnknown bool              // The upstream tracking state could not be established.
	Remote          mo.Option[string] // Preferred configured remote, if any.
	Remotes         []string          // Available configured remote names.
	Ahead           int               // Local commits not present in the upstream.
	Behind          int               // Upstream commits not present locally.
	HasConflicts    bool              // The index contains unresolved conflicts.
	ConflictFiles   []string          // Checkout-relative paths with unresolved conflicts.
	BaseRef         mo.Option[string] // Resolved base for the current comparison.
	DefaultBaseRef  mo.Option[string] // Base that would be used without a manual selection.
	CompareRefs     []string          // Refs available as comparison bases.
	LocalBranches   []string          // Branches available in the local repository.
	HistoryError    mo.Option[string] // Diagnostic for history inspection independent of local edits.
}

// CommittedFile describes a file changed in a historical comparison.
type CommittedFile struct {
	Path       string            // Checkout-relative destination path.
	OldPath    mo.Option[string] // Source path of a rename or copy.
	Status     string            // Git change kind: A, M, D, R, C, or T.
	Added      mo.Option[int]    // Added lines when textual statistics are available.
	Removed    mo.Option[int]    // Removed lines when textual statistics are available.
	Preview    review.Preview    // Availability of a textual patch.
	Diagnostic mo.Option[string] // Reason a patch cannot be shown, if applicable.
}

// CommittedChanges describes committed differences relative to a selected base.
type CommittedChanges struct {
	BaseRef     string          // Ref used as the comparison base.
	CommitCount int             // Commits in HEAD not reachable from the base.
	Files       []CommittedFile // Paths changed by the comparison.
}

// CommitSummary identifies a commit in recent history.
type CommitSummary struct {
	OID           string // Full commit ID.
	ShortOID      string // Abbreviated commit ID for display.
	Subject       string // First line of the commit message.
	Author        string // Commit author.
	CommittedAtMs int64  // Commit timestamp in Unix milliseconds.
}

// CommitDetail describes the selected commit and its changed paths.
type CommitDetail struct {
	CommitSummary                 // Identity and metadata of the selected commit.
	Files         []CommittedFile // Changes introduced by the selected commit.
}

// ComparisonBaseResolution separates the automatic base from a manual selection.
type ComparisonBaseResolution struct {
	DefaultBaseRef mo.Option[string] // Automatic comparison target.
	BaseRef        mo.Option[string] // Effective target including any override.
}

// ComparisonBaseInput contains observed refs and validated checkout choices.
type ComparisonBaseInput struct {
	CurrentBranch    mo.Option[string] // Short local branch name.
	Detached         bool              // HEAD is not attached to a branch.
	RequestedBase    mo.Option[string] // Valid manual selection.
	WorktreeBase     mo.Option[string] // Valid recorded creation base.
	LocalDefaultRef  mo.Option[string] // Full local default branch ref.
	RemoteDefaultRef mo.Option[string] // Preferred remote's default tracking ref.
	FirstLocalRef    mo.Option[string] // Fallback when no default is known.
}

// ResolveComparisonBase selects the default and effective committed diff targets.
func (in ComparisonBaseInput) ResolveComparisonBase() ComparisonBaseResolution {
	const localPrefix = "refs/heads/"
	current := mo.None[string]()
	if branch, ok := in.CurrentBranch.Get(); ok && !in.Detached {
		current = mo.Some(localPrefix + branch)
	}
	base := in.WorktreeBase
	// Direct checkout records the branch itself, which would hide its commits.
	if base.IsNone() || base == current {
		base = in.LocalDefaultRef
		if base.IsNone() || (base == current && in.RemoteDefaultRef.IsSome()) {
			base = in.RemoteDefaultRef
		}
		if base.IsNone() {
			base = in.FirstLocalRef
		}
	}
	effective := in.RequestedBase
	if effective.IsNone() {
		effective = base
	}
	return ComparisonBaseResolution{
		DefaultBaseRef: base,
		BaseRef:        effective,
	}
}

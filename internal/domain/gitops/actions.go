package gitops

import "github.com/samber/mo"

// PushErrorKind classifies a failed push for recovery guidance.
type PushErrorKind string

// Push failures distinguish transport problems, non-fast-forward updates, and other rejections.
const (
	PushErrorTransport      PushErrorKind = "transport"
	PushErrorNonFastForward PushErrorKind = "non_fast_forward"
	PushErrorRejected       PushErrorKind = "rejected"
	PushErrorUnknown        PushErrorKind = "unknown"
)

// CommitResult reports a local commit independently of an optional subsequent push.
type CommitResult struct {
	Committed     bool                     // The local commit completed.
	CommitOID     string                   // Full ID of the new commit.
	ShortOID      string                   // Abbreviated ID of the new commit.
	PushSucceeded mo.Option[bool]          // Outcome of the push, absent if none was requested.
	PushError     mo.Option[string]        // Original diagnostic from a failed push.
	PushErrorKind mo.Option[PushErrorKind] // Failure classification for the push.
}

// PushResult describes the destination and classifies a failure returned alongside it.
type PushResult struct {
	Remote            string                   // Remote receiving the push.
	DestinationBranch string                   // Branch updated on that remote.
	SetUpstream       bool                     // The push established tracking for the local branch.
	ErrorKind         mo.Option[PushErrorKind] // Classification when the push fails.
}

// FetchResult reports which remote was refreshed.
type FetchResult struct {
	Remote string // Remote Git fetched from.
}

// PullResult reports the change in HEAD after a fast-forward-only pull.
type PullResult struct {
	PreviousHeadOID string // Commit before pulling.
	HeadOID         string // Commit after pulling, unchanged if already up to date.
}

// CheckoutResult identifies the branch selected in the checkout.
type CheckoutResult struct {
	Branch  string // Branch selected after the operation.
	Created bool   // The operation created the branch.
}

// DeleteUntrackedResult lists the confirmed paths that were removed.
type DeleteUntrackedResult struct {
	DeletedPaths []string // Removed paths relative to the checkout root.
}

// ReviewProvider identifies the kind of hosting service on a remote.
type ReviewProvider string

// Review providers distinguish supported hosting services from unsupported or absent remotes.
const (
	ProviderGitHub      ReviewProvider = "github"
	ProviderGitLab      ReviewProvider = "gitlab"
	ProviderUnsupported ReviewProvider = "unsupported"
	ProviderNone        ReviewProvider = "none"
)

// ReviewCLIStatus describes readiness to invoke a hosting CLI.
type ReviewCLIStatus string

// CLI states distinguish local installation and authentication from remote support.
const (
	CLIReady           ReviewCLIStatus = "ready"
	CLIMissing         ReviewCLIStatus = "missing"
	CLIUnauthenticated ReviewCLIStatus = "unauthenticated"
	CLIUnsupportedHost ReviewCLIStatus = "unsupported_host"
	CLINoRemote        ReviewCLIStatus = "no_remote"
	CLIError           ReviewCLIStatus = "error"
)

// ReviewLookupStatus reports whether a search found an active or matching merged review.
type ReviewLookupStatus string

// Lookup states distinguish confirmed absence from unavailable or failed searches.
const (
	LookupFound       ReviewLookupStatus = "found"
	LookupNotFound    ReviewLookupStatus = "not_found"
	LookupUnavailable ReviewLookupStatus = "unavailable"
	LookupError       ReviewLookupStatus = "error"
)

// HostedReviewState classifies the lifecycle state reported by the hosting service.
type HostedReviewState string

// Hosted review states distinguish active open reviews from already merged ones.
const (
	ReviewStateOpen   HostedReviewState = "open"
	ReviewStateMerged HostedReviewState = "merged"
)

// HostedReview identifies a pull request or merge request on the selected remote.
type HostedReview struct {
	Number  int               // Review number within the repository.
	Title   string            // Title reported by the host.
	URL     string            // Browser URL for the review.
	Draft   bool              // Whether the review was opened as a draft.
	State   HostedReviewState // Lifecycle state reported by the host.
	HeadOID mo.Option[string] // Head commit ID reported by the host, when available.
}

// ReviewStatus describes the review target, Git readiness, and hosted lookup outcome.
type ReviewStatus struct {
	Provider        ReviewProvider          // Hosting service associated with the remote.
	Host            mo.Option[string]       // Hostname of the remote.
	Repo            mo.Option[string]       // Repository path within the host.
	Remote          mo.Option[string]       // Configured remote selected for the review.
	CLIName         mo.Option[string]       // Hosting executable needed for this provider.
	CLIStatus       ReviewCLIStatus         // Current CLI readiness.
	CLIReason       mo.Option[string]       // Diagnostic explaining why the CLI cannot be used.
	SourceBranch    string                  // Branch proposed for review.
	TargetBranch    string                  // Branch the review would merge into.
	SourceTipOID    mo.Option[string]       // Observed source tip.
	TargetTipOID    mo.Option[string]       // Observed target tip.
	SourcePublished bool                    // The source is published on the selected remote.
	SourceAhead     int                     // Local source commits not present on the remote source branch.
	SourceBehind    int                     // Remote source commits not present on the local source branch.
	SameBranch      bool                    // Source and target name the same branch.
	CommitCount     int                     // Source commits not reachable from the target.
	LookupStatus    ReviewLookupStatus      // Outcome of the hosted review search.
	LookupError     mo.Option[string]       // Diagnostic from a failed search.
	Existing        mo.Option[HostedReview] // Open review, or a merged review matching the source tip, if found.
	SourceBranches  []string                // Candidate source branches.
	TargetBranches  []string                // Candidate target branches.
}

// CreateReviewResult reports the hosted review created by an explicit submission.
type CreateReviewResult struct {
	Review HostedReview // Created review, including the URL to open.
}

// DraftCommitResult contains the generated message and the snapshot it describes.
type DraftCommitResult struct {
	Message   string // Editable commit message.
	IndexHash string // Staged snapshot used as input.
	Truncated bool   // The prompt omitted content to fit its budget.
}

// DraftReviewResult contains editable text for the selected branch pair.
type DraftReviewResult struct {
	Title       string // Generated review title.
	Description string // Generated review description.
	Truncated   bool   // The prompt omitted content to fit its budget.
}

// WritingBackend describes a configured backend with isolated text generation support.
type WritingBackend struct {
	Name       string            // Configured backend name.
	Available  bool              // The backend can currently generate text.
	Diagnostic mo.Option[string] // Reason generation is currently unavailable.
}

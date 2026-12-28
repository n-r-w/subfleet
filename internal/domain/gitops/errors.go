package gitops

import "errors"

// Operation failures classified independently of Git or hosting CLI diagnostics.
var (
	ErrStaleIndex          = errors.New("the staged changes have changed")
	ErrBranchChanged       = errors.New("the checked-out branch has changed")
	ErrNothingStaged       = errors.New("nothing is staged")
	ErrUnresolvedConflicts = errors.New("the checkout has unresolved conflicts")
	ErrLeaseRejected       = errors.New("the push lease was rejected")
	ErrDiverged            = errors.New("the branches have diverged")
	ErrCheckoutConflict    = errors.New("switching branches would overwrite local changes")
	ErrInvalidPath         = errors.New("invalid checkout path")
	ErrInvalidRef          = errors.New("invalid Git ref")
	ErrNotUntracked        = errors.New("the path is not an untracked file")
	ErrNothingToDiscard    = errors.New("there are no tracked edits to discard")
	ErrNoRemote            = errors.New("no Git remote is available")
	ErrDetachedHead        = errors.New("HEAD is detached")
	ErrUnbornBranch        = errors.New("the current branch has no commits")
	ErrNoWritingBackend    = errors.New("no writing backend is available")
	ErrReviewNotReady      = errors.New("the hosted review is not ready to submit")
	ErrDuplicateReview     = errors.New("an open review already exists")
	ErrSameBranch          = errors.New("source and target are the same branch")
)

// CommandError associates an operation failure with its original CLI diagnostic.
type CommandError struct {
	Cause  error  // Classified failure usable with errors.Is.
	Stderr string // Original stderr, without normalization.
}

// Error reports the failure and any original diagnostic.
func (e *CommandError) Error() string {
	const separator = ": "
	if e.Cause == nil {
		return e.Stderr
	}
	if e.Stderr == "" {
		return e.Cause.Error()
	}
	return e.Cause.Error() + separator + e.Stderr
}

// Unwrap exposes the classified failure.
func (e *CommandError) Unwrap() error { return e.Cause }

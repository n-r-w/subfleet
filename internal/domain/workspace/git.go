package workspace

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/samber/mo"
)

// GitRef describes a local branch or remote-tracking ref and its observed tracking state.
type GitRef struct {
	// Ref is the full Git ref used for selection.
	Ref string
	// Name is the short display name.
	Name string
	// LocalBranch is the branch name in the heads namespace, when known.
	LocalBranch string
	// OID is the object ID at the tip of the ref.
	OID string
	// Remote is the owning remote for a remote-tracking ref.
	Remote mo.Option[string]
	// Upstream is the configured tracking ref for a local branch.
	Upstream mo.Option[string]
	// Behind counts commits present on the upstream but not on the local branch, when known.
	Behind mo.Option[int]
	// Ahead counts commits present on the local branch but not its upstream, when known.
	Ahead mo.Option[int]
	// CommittedAt records the tip commit's committer timestamp.
	CommittedAt time.Time
}

// OccupancyKind classifies which checkout occupies a branch.
type OccupancyKind string

// Occupancy kinds distinguish the main checkout from registered and unregistered linked checkouts.
const (
	// OccupancyMainCheckout identifies the main checkout.
	OccupancyMainCheckout OccupancyKind = "main_checkout"
	// OccupancyRegisteredWorktree identifies a registered linked checkout.
	OccupancyRegisteredWorktree OccupancyKind = "registered_worktree"
	// OccupancyExternalWorktree identifies an unregistered linked checkout.
	OccupancyExternalWorktree OccupancyKind = "external_worktree"
)

// BranchOccupancy describes a checkout that holds a local branch.
type BranchOccupancy struct {
	// Kind classifies the occupying checkout.
	Kind OccupancyKind
	// Path is the canonical checkout path.
	Path string
	// WorktreeID identifies the checkout in the registry, when registered.
	WorktreeID mo.Option[string]
	// Prunable records whether Git considers the checkout stale.
	Prunable bool
}

// WorktreeGitStatus is the observed Git state used to evaluate managed worktree removal.
type WorktreeGitStatus struct {
	// Branch is the checked-out branch, absent for detached HEAD.
	Branch mo.Option[string]
	// Detached reports whether HEAD points to an object rather than a branch.
	Detached bool
	// HeadOID is the observed HEAD object ID, when present.
	HeadOID mo.Option[string]
	// ModifiedCount counts changed tracked files.
	ModifiedCount int
	// UntrackedCount counts untracked files.
	UntrackedCount int
	// DirtySubmodules records whether a submodule has uncommitted changes.
	DirtySubmodules bool
	// IgnoredPresent records the presence of ignored files.
	IgnoredPresent bool
	// UnpushedCount counts commits not present on the upstream or authoritative remote default, when known.
	UnpushedCount mo.Option[int]
	// DetachedUnreferencedCommits records detached work that would be left unreferenced.
	DetachedUnreferencedCommits bool
	// Locked records whether Git has locked the worktree.
	Locked bool
	// Merged records whether the branch is merged into an authoritative distinct target.
	Merged bool
	// CanDeleteBranch reports whether the observed branch passes the optional deletion checks.
	CanDeleteBranch bool
}

// CheckoutInfo records the identity and current HEAD of an existing checkout.
type CheckoutInfo struct {
	// Root is the canonical checkout root.
	Root string
	// GitCommonDir is the canonical shared Git metadata directory, when present.
	GitCommonDir mo.Option[string]
	// Branch is the observed local branch, absent for detached HEAD.
	Branch mo.Option[string]
	// HeadOID is the observed detached HEAD object ID, when available.
	HeadOID mo.Option[string]
	// IsLinked reports whether this is a linked worktree.
	IsLinked bool
	// Detached reports whether HEAD points to an object rather than a branch.
	Detached bool
	// Bare reports whether the target is a bare Git repository.
	Bare bool
	// MissingOnDisk reports that no usable checkout was observed at the requested directory.
	MissingOnDisk bool
}

// UnavailableCheckout returns a read observation with no usable live identity or HEAD.
func UnavailableCheckout() CheckoutInfo {
	return CheckoutInfo{
		Root:          "",
		GitCommonDir:  mo.None[string](),
		Branch:        mo.None[string](),
		HeadOID:       mo.None[string](),
		IsLinked:      false,
		Detached:      false,
		Bare:          false,
		MissingOnDisk: true,
	}
}

// MatchesMain verifies the live path and repository of a registered main checkout.
func (c CheckoutInfo) MatchesMain(rootPath, common string) bool {
	return !c.MissingOnDisk && !c.IsLinked && !c.Bare && c.Root != "" && rootPath != "" && common != "" &&
		filepath.Clean(c.Root) == filepath.Clean(rootPath) && c.GitCommonDir == mo.Some(common)
}

// MatchesLinked verifies the live path and repository of a registered linked checkout.
func (c CheckoutInfo) MatchesLinked(path string, common mo.Option[string]) bool {
	return !c.MissingOnDisk && c.IsLinked && !c.Bare && c.Root == path &&
		common.IsSome() && c.GitCommonDir == common
}

// BranchAvailability describes whether a local branch can be checked out.
type BranchAvailability struct {
	// Exists records whether the local branch ref exists.
	Exists bool
	// Occupied records whether any checkout already holds the branch.
	Occupied bool
}

// LinkedWorktreeEntry represents one entry from Git's worktree inventory.
type LinkedWorktreeEntry struct {
	// Path is the checkout path reported by Git.
	Path string
	// HeadOID is the object ID reported by Git for this checkout, when available.
	HeadOID mo.Option[string]
	// Branch is the observed local branch, when present.
	Branch mo.Option[string]
	// Detached records whether the checkout has a detached HEAD.
	Detached bool
	// Bare records whether this entry is a bare repository.
	Bare bool
	// Prunable records whether Git considers the entry stale.
	Prunable bool
	// Locked records whether Git has locked this checkout.
	Locked bool
	// IsMain identifies the main entry in the worktree inventory.
	IsMain bool
}

// EligibleForInspection filters inventory entries before filesystem verification.
func (e LinkedWorktreeEntry) EligibleForInspection(scratchPatterns []string, allowMain bool) bool {
	if e.Bare || e.Prunable || e.Path == "" || (e.IsMain && !allowMain) {
		return false
	}
	// Include the final directory when matching slash-delimited patterns.
	path := e.Path + "/"
	for _, pattern := range scratchPatterns {
		if pattern != "" && strings.Contains(path, pattern) {
			return false
		}
	}
	return true
}

// EligibleForImport admits only inspectable linked checkouts with a named branch.
func (e LinkedWorktreeEntry) EligibleForImport(scratchPatterns []string) bool {
	return e.EligibleForInspection(scratchPatterns, false) && !e.Detached && e.Branch.OrEmpty() != ""
}

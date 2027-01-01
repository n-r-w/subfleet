// Package workspace manages registered projects and Git worktrees.
package workspace

import (
	"context"
	"io"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// GitAdapter provides Git checkout, ref, and worktree operations.
type GitAdapter interface {
	InitRepository(context.Context, string) error
	CloneRepository(context.Context, string, string) error
	ResolveMainCheckout(context.Context, string) (MainCheckoutInfo, error)
	InspectCheckout(context.Context, string) (workspace.CheckoutInfo, error)
	ListRefs(context.Context, string) (RawGitRefs, error)
	FetchRemote(context.Context, string, string) error
	CheckRefFormat(context.Context, string) error
	ResolveCommitOID(context.Context, string, string) (string, error)
	ListLinkedWorktrees(context.Context, string) ([]workspace.LinkedWorktreeEntry, error)
	BranchAvailability(context.Context, string, string) (workspace.BranchAvailability, error)
	AddWorktree(context.Context, AddWorktreeParams) error
	RunSetupScript(context.Context, SetupScriptParams) error
	InspectWorktreeStatus(context.Context, StatusParams) (workspace.WorktreeGitStatus, error)
	FindNestedCheckout(context.Context, string) error
	RemoveWorktree(context.Context, string, string, bool) error
	DeleteBranchCAS(context.Context, string, string, string) error
}

// MainCheckoutInfo identifies a repository and its canonical main checkout.
type MainCheckoutInfo struct {
	// RootPath is the canonical main checkout directory.
	RootPath string
	// GitCommonDir is the canonical shared Git metadata directory.
	GitCommonDir string
	// Name is the repository name derived from its main checkout directory.
	Name string
}

// RawGitRefs contains Git-only ref choices and worktree occupancy.
type RawGitRefs struct {
	// Remotes lists the configured Git remotes.
	Remotes []string
	// DefaultRemote is the preferred remote, if one is configured.
	DefaultRemote mo.Option[string]
	// DefaultBranch is the branch name corresponding to the authoritative default ref.
	DefaultBranch mo.Option[string]
	// DefaultRef is the fully qualified authoritative default ref.
	DefaultRef mo.Option[string]
	// PickerDefault is the suggested fully qualified ref for a new checkout.
	PickerDefault mo.Option[string]
	// Local lists local branches.
	Local []workspace.GitRef
	// Remote lists remote-tracking branches.
	Remote []workspace.GitRef
	// Worktrees lists raw occupancy, including stale entries.
	Worktrees []workspace.LinkedWorktreeEntry
}

// SetupScriptParams describes a shell setup script and its combined output stream.
type SetupScriptParams struct {
	// Script is the multiline shell body.
	Script string
	// RootPath is the main checkout directory.
	RootPath string
	// WorktreePath is the new checkout and script working directory.
	WorktreePath string
	// Branch is the checked-out branch.
	Branch string
	// ProjectName is the registered project name.
	ProjectName string
	// Output receives combined standard output and error.
	Output io.Writer
}

// StatusParams identifies the checkout and its recorded starting ref.
type StatusParams struct {
	DisplayOnly bool            // Omit removal safety evidence.
	KnownLocked mo.Option[bool] // Lock state from the display inventory, if available.
	// RepoRoot is the main checkout used for repository-wide facts.
	RepoRoot string
	// WorktreePath is the checkout being inspected.
	WorktreePath string
	// BaseRef is the optional recorded starting ref.
	BaseRef mo.Option[string]
}

// AddWorktreeMode selects how a worktree attaches to a branch.
type AddWorktreeMode uint8

// Worktree add modes distinguish new, tracking, and existing branches.
const (
	// AddNewBranch creates a branch without upstream tracking.
	AddNewBranch AddWorktreeMode = iota
	// AddRemoteBranch creates a local branch tracking a remote-only branch.
	AddRemoteBranch
	// AddLocalBranch checks out an existing local branch.
	AddLocalBranch
)

// AddWorktreeParams describes one Git worktree creation.
type AddWorktreeParams struct {
	// RepoRoot is the main checkout.
	RepoRoot string
	// TargetPath is the new checkout path.
	TargetPath string
	// Branch is the short local branch name.
	Branch string
	// BaseRef is the resolved starting commit or fully qualified remote-tracking ref.
	BaseRef string
	// Mode selects the branch creation or checkout operation.
	Mode AddWorktreeMode
}

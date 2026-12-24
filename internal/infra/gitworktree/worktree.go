package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Worktree Git subcommands and porcelain attributes.
const (
	worktreeList      = "list"
	worktreeAdd       = "add"
	worktreeRemove    = "remove"
	worktreePorcelain = "--porcelain"
	worktreeOID       = "HEAD"
	worktreeBranch    = "branch"
	worktreeDetached  = "detached"
	worktreeBare      = "bare"
	worktreePrunable  = "prunable"
	worktreeLocked    = "locked"
)

// ListLinkedWorktrees returns Git's inventory, including the main entry and stale registrations.
func (*Service) ListLinkedWorktrees(ctx context.Context, repoRoot string) ([]workspace.LinkedWorktreeEntry, error) {
	return listWorktrees(ctx, []string{gitChangeDirectory, repoRoot})
}

// listWorktrees uses one parser for both checkout and common-directory lookups.
func listWorktrees(ctx context.Context, scope []string) ([]workspace.LinkedWorktreeEntry, error) {
	out, err := runGit(
		ctx,
		localTimeout,
		scope,
		[]string{worktreeCommand, worktreeList, worktreePorcelain, zeroTerminated},
	)
	if err != nil {
		return nil, err
	}
	return parseWorktrees(out), nil
}

// parseWorktrees decodes NUL-delimited key/value records without unquoting paths or reasons.
func parseWorktrees(out string) []workspace.LinkedWorktreeEntry {
	var entries []workspace.LinkedWorktreeEntry
	var entry workspace.LinkedWorktreeEntry
	for record := range strings.SplitSeq(out, "\x00") {
		if record == "" {
			if entry.Path != "" {
				entries = append(entries, entry)
				entry = workspace.LinkedWorktreeEntry{}
			}
			continue
		}
		key, value, _ := strings.Cut(record, " ")
		switch key {
		case worktreeCommand:
			entry = workspace.LinkedWorktreeEntry{
				Path:     value,
				HeadOID:  mo.None[string](),
				Branch:   mo.None[string](),
				Detached: false,
				Bare:     false,
				Prunable: false,
				Locked:   false,
				IsMain:   len(entries) == 0,
			}
		case worktreeOID:
			entry.HeadOID = mo.TupleToOption(value, isObjectID(value) && strings.Trim(value, "0") != "")
		case worktreeBranch:
			entry.Branch = mo.EmptyableToOption(strings.TrimPrefix(value, localRefPrefix))
		case worktreeDetached:
			entry.Detached = true
		case worktreeBare:
			entry.Bare = true
		case worktreePrunable:
			entry.Prunable = true
		case worktreeLocked:
			entry.Locked = true
		}
	}
	return entries
}

// BranchAvailability reports the local ref and any checkout occupying it, including stale entries.
func (*Service) BranchAvailability(
	ctx context.Context,
	gitCommonDir, branch string,
) (workspace.BranchAvailability, error) {
	scope := []string{gitDirOption + gitCommonDir}
	exists, err := localBranchExists(ctx, scope, branch)
	if err != nil {
		return workspace.BranchAvailability{}, err
	}
	entries, err := listWorktrees(ctx, scope)
	if err != nil {
		return workspace.BranchAvailability{}, err
	}
	return workspace.BranchAvailability{
		Exists:   exists,
		Occupied: branchOccupied(entries, branch, ""),
	}, nil
}

// localBranchExists looks up only the exact local ref, not tags, object IDs, or revision shorthand.
func localBranchExists(ctx context.Context, scope []string, branch string) (bool, error) {
	const showRef, verify, quiet = "show-ref", "--verify", "--quiet"
	_, err := runGit(ctx, localTimeout, scope, []string{showRef, verify, quiet, endOptions, localRefPrefix + branch})
	if gitExit(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// branchOccupied checks live and prunable checkouts, excluding only the requested checkout.
func branchOccupied(entries []workspace.LinkedWorktreeEntry, branch, except string) bool {
	for _, entry := range entries {
		if entry.Path != except && entry.Branch.OrEmpty() == branch {
			return true
		}
	}
	return false
}

// AddWorktree attaches the new checkout to a new, tracking, or existing local branch.
func (*Service) AddWorktree(ctx context.Context, params wsuc.AddWorktreeParams) error {
	const noTrack, track, newBranch = "--no-track", "--track", "-b"
	args := []string{worktreeCommand, worktreeAdd}
	switch params.Mode {
	case wsuc.AddNewBranch:
		if err := clearTrackingIfBranchAbsent(ctx, params.RepoRoot, params.Branch); err != nil {
			return err
		}
		args = append(args, noTrack, newBranch, params.Branch, endOptions, params.TargetPath, params.BaseRef)
	case wsuc.AddRemoteBranch:
		if !strings.HasPrefix(params.BaseRef, remoteRefPrefix) {
			return errors.New("tracking checkout requires a fully qualified remote-tracking ref")
		}
		args = append(args, track, newBranch, params.Branch, endOptions, params.TargetPath, params.BaseRef)
	case wsuc.AddLocalBranch:
		if params.Branch == "" || strings.HasPrefix(params.Branch, localRefPrefix) {
			return errors.New("local checkout requires a short branch name")
		}
		// Git accepts arbitrary revisions here and would detach HEAD if no local branch matched.
		exists, err := localBranchExists(ctx, []string{gitChangeDirectory, params.RepoRoot}, params.Branch)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("local branch %q does not exist", params.Branch)
		}
		args = append(args, endOptions, params.TargetPath, params.Branch)
	default:
		return fmt.Errorf("invalid worktree add mode %d", params.Mode)
	}
	_, err := gitAt(ctx, mutationTimeout, params.RepoRoot, args...)
	return err
}

// RemoveWorktree asks Git to remove exactly one checkout, optionally discarding uncommitted changes.
func (*Service) RemoveWorktree(ctx context.Context, repoRoot, targetPath string, force bool) error {
	const forceOption = "-f"
	args := []string{worktreeCommand, worktreeRemove}
	if force {
		args = append(args, forceOption)
	}
	_, err := gitAt(ctx, mutationTimeout, repoRoot, append(args, endOptions, targetPath)...)
	return err
}

// DeleteBranchCAS deletes a branch only if Git still observes the reviewed tip.
func (*Service) DeleteBranchCAS(ctx context.Context, repoRoot, branch, expectedOID string) error {
	const updateRef, deleteOption = "update-ref", "-d"
	if branch == "" || !isObjectID(expectedOID) {
		return errors.New("branch deletion requires a branch name and full expected object ID")
	}
	_, err := gitAt(
		ctx,
		mutationTimeout,
		repoRoot,
		updateRef,
		deleteOption,
		endOptions,
		localRefPrefix+branch,
		expectedOID,
	)
	if err != nil {
		return err
	}
	if cleanupErr := clearTrackingIfBranchAbsent(ctx, repoRoot, branch); cleanupErr != nil {
		return errors.Join(workspace.ErrBranchTrackingCleanup, cleanupErr)
	}
	return nil
}

// clearTrackingIfBranchAbsent removes only upstream keys, leaving all other branch settings intact.
func clearTrackingIfBranchAbsent(ctx context.Context, root, branch string) error {
	exists, err := localBranchExists(ctx, []string{gitChangeDirectory, root}, branch)
	if err != nil || exists {
		return err
	}
	const local, unsetAll = "--local", "--unset-all"
	const noMatchingKey, noEffectiveKey = 5, 1
	for _, suffix := range [...]string{".remote", ".merge"} {
		key := "branch." + branch + suffix
		// An absent effective key needs no config lock or local mutation.
		if _, readErr := gitAt(ctx, localTimeout, root, configCommand, configGet, key); readErr != nil {
			if gitExit(readErr, noEffectiveKey) {
				continue
			}
			return readErr
		}
		if _, unsetErr := gitAt(ctx, mutationTimeout, root, configCommand, local, unsetAll, key); unsetErr != nil &&
			!gitExit(unsetErr, noMatchingKey) {
			return unsetErr
		}
		// Included or global config is not ours to change. Refuse to inherit it.
		_, readErr := gitAt(ctx, localTimeout, root, configCommand, configGet, key)
		if readErr == nil {
			return fmt.Errorf("%w: branch tracking key %q is still configured", workspace.ErrInvalidRequest, key)
		}
		if !gitExit(readErr, noEffectiveKey) {
			return readErr
		}
	}
	return nil
}

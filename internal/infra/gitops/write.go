package gitops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// Common checkout mutation command names.
const (
	checkoutCommand = "checkout"
	switchCommand   = "switch"
	branchCreate    = "-b"
	keepIgnored     = "--no-overwrite-ignore"
)

// Stage adds the selected admitted paths, without recursing into untracked replacements of tracked files.
func (s *Service) Stage(ctx context.Context, root string, paths []string, all bool) error {
	if err := s.validateSelection(root, paths, all); err != nil {
		return err
	}
	index, err := s.readIndex(ctx, root)
	if err != nil {
		return err
	}
	state, err := readStatus(ctx, root, allUntracked, read, index.excludes)
	if err != nil {
		return err
	}
	var tracked, newPaths []string
	for _, entry := range state.entries {
		if !selected(entry.path, paths, all) || s.pathError(root, entry.path) != nil {
			continue
		}
		if entry.kind == untracked {
			newPaths = append(newPaths, entry.path)
		} else if entry.y != unchanged || entry.kind == unmerged {
			tracked = append(tracked, entry.path)
		}
	}
	const add, update, allChanges = "add", "-u", "-A"
	if len(tracked) > 0 {
		args := append([]string{add, update, endOptions}, tracked...)
		if addErr := run(ctx, root, write|literal, nil, io.Discard, args...); addErr != nil {
			return addErr
		}
	}
	if len(newPaths) == 0 {
		return nil
	}
	args := append([]string{add, allChanges, endOptions}, newPaths...)
	return run(ctx, root, write|literal, nil, io.Discard, args...)
}

// Unstage removes changes from the index but preserves staged files' working copies.
func (s *Service) Unstage(ctx context.Context, root string, paths []string, all bool) error {
	if err := s.validateSelection(root, paths, all); err != nil {
		return err
	}
	state, flags, err := s.mutationStatus(ctx, root)
	if err != nil {
		return err
	}
	var target []string
	for path := range flags {
		if selected(path, paths, all) {
			target = append(target, path)
		}
	}
	if len(target) == 0 {
		return nil
	}
	const reset, remove, recursive, force = "reset", "rm", "-r", "-f"
	if state.unborn {
		// Before the first commit there is no HEAD to reset to. --cached leaves later local edits intact.
		return run(ctx, root, write|literal, nil, io.Discard,
			append([]string{remove, cached, recursive, force, endOptions}, target...)...)
	}
	return run(ctx, root, write|literal, nil, io.Discard, append([]string{reset, head, endOptions}, target...)...)
}

// mutationStatus reads the admitted index and status, including intent-to-add alongside X flags.
func (s *Service) mutationStatus(ctx context.Context, root string) (checkoutStatus, map[string]byte, error) {
	index, state, err := s.readTrackedStatus(ctx, root)
	if err != nil {
		return checkoutStatus{}, nil, err
	}
	flags, err := s.stagedFlags(ctx, root, index, state)
	return state, flags, err
}

// DiscardTracked restores selected unstaged edits and non-forcibly restores deleted tracked files.
func (s *Service) DiscardTracked(ctx context.Context, root string, paths []string, all bool) error {
	if err := s.validateSelection(root, paths, all); err != nil {
		return err
	}
	state, flags, err := s.mutationStatus(ctx, root)
	if err != nil {
		return err
	}
	mods, removals := s.discardPaths(root, paths, all, state.entries, flags)
	if len(mods)+len(removals) == 0 {
		return gitops.ErrNothingToDiscard
	}
	if len(mods) > 0 {
		args := append([]string{checkoutCommand, endOptions}, mods...)
		if checkoutErr := run(ctx, root, write|literal, nil, io.Discard, args...); checkoutErr != nil {
			return checkoutErr
		}
	}
	if len(removals) == 0 {
		return nil
	}
	// checkout-index without --force refuses a replacement directory and leaves its untracked children alone.
	const checkoutIndex = "checkout-index"
	args := append([]string{checkoutIndex, endOptions}, removals...)
	return run(ctx, root, write|literal, nil, io.Discard, args...)
}

// discardPaths selects ordinary tracked worktree changes without interpreting unstaged additions as tracked files.
func (s *Service) discardPaths(
	root string, paths []string, all bool, entries []statusEntry, flags map[string]byte,
) (mods, removals []string) {
	for _, entry := range entries {
		if entry.kind == unmerged || entry.submodule || flags[entry.path] == intentToAdd ||
			!selected(entry.path, paths, all) || s.pathError(root, entry.path) != nil {
			continue
		}
		switch entry.y {
		case modified, typeChanged:
			mods = append(mods, entry.path)
		case deleted:
			removals = append(removals, entry.path)
		}
	}
	return mods, removals
}

// DeleteUntracked verifies all exact leaves before removing any of them within the checkout root.
func (s *Service) DeleteUntracked(ctx context.Context, root string, paths []string) (_ []string, err error) {
	if validationErr := s.validateSelection(root, paths, false); validationErr != nil {
		return nil, validationErr
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	checked, err := checkLeaves(dir, paths)
	if err != nil {
		return nil, err
	}
	if verifyErr := verifyUntracked(ctx, root, checked); verifyErr != nil {
		return nil, verifyErr
	}
	removed := make([]string, 0, len(checked))
	for _, path := range checked {
		if cancelErr := ctx.Err(); cancelErr != nil {
			return removed, cancelErr
		}
		if removeErr := dir.Remove(path); removeErr != nil {
			return removed, removeErr
		}
		removed = append(removed, path)
	}
	return removed, nil
}

// checkLeaves rejects directory selectors before invoking Git with the exact leaf paths.
func checkLeaves(dir *os.Root, paths []string) ([]string, error) {
	unique := make(map[string]struct{}, len(paths))
	checked := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, duplicate := unique[path]; duplicate {
			continue
		}
		info, err := dir.Lstat(path)
		if err != nil {
			return nil, errors.Join(gitops.ErrNotUntracked, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%w: %q", gitops.ErrNotUntracked, path)
		}
		unique[path] = struct{}{}
		checked = append(checked, path)
	}
	return checked, nil
}

// verifyUntracked rejects every path with a tracked or staged record, even if it also has an untracked replacement.
func verifyUntracked(ctx context.Context, root string, paths []string) error {
	state, err := readStatus(ctx, root, allUntracked, read|literal, paths)
	if err != nil {
		return err
	}
	onlyUntracked := make(map[string]bool)
	for _, entry := range state.entries {
		if entry.kind != untracked {
			onlyUntracked[entry.path] = false
		} else if _, exists := onlyUntracked[entry.path]; !exists {
			onlyUntracked[entry.path] = true
		}
	}
	for _, path := range paths {
		if !onlyUntracked[path] {
			return fmt.Errorf("%w: %q", gitops.ErrNotUntracked, path)
		}
	}
	return nil
}

// Commit records only the index, passing the operator's message on stdin.
func (*Service) Commit(ctx context.Context, root, message string) (oid, shortOID string, err error) {
	const commit, fileOption, stdin = "commit", "--file", "-"
	commitErr := run(ctx, root, write, strings.NewReader(message), io.Discard, commit, fileOption, stdin)
	if commitErr != nil {
		return "", "", commitErr
	}
	commits, err := historyLog(ctx, root, head, 1)
	if err != nil {
		return "", "", err
	}
	return commits[0].OID, commits[0].ShortOID, nil
}

// CheckoutBranch creates or switches a branch without overwriting ignored or dirty files.
func (s *Service) CheckoutBranch(ctx context.Context, root, branch string, create bool) (gitops.CheckoutResult, error) {
	if err := s.validateBranch(ctx, branch); err != nil {
		return gitops.CheckoutResult{}, err
	}
	args := []string{switchCommand, keepIgnored, endOptions, branch}
	if create {
		const switchCreate = "-c"
		args = []string{switchCommand, keepIgnored, switchCreate, branch}
		if _, err := s.worktrees.ResolveCommitOID(ctx, root, head); exited(err, gitFatal) && unbornHEAD(ctx, root) {
			args = []string{checkoutCommand, branchCreate, branch}
		} else if err != nil {
			return gitops.CheckoutResult{}, err
		}
	}
	if err := run(ctx, root, write, nil, io.Discard, args...); err != nil {
		return gitops.CheckoutResult{}, checkoutFailure(err)
	}
	return gitops.CheckoutResult{
		Branch:  branch,
		Created: create,
	}, nil
}

// validateBranch accepts Git's literal branch grammar, not revision or option syntax.
func (s *Service) validateBranch(ctx context.Context, branch string) error {
	if err := s.worktrees.CheckRefFormat(ctx, branch); err != nil {
		return errors.Join(gitops.ErrInvalidRef, err)
	}
	return nil
}

// checkoutFailure preserves Git's original diagnostic while classifying local overwrite refusal.
func checkoutFailure(err error) error {
	const overwrite = "would be overwritten by"
	if strings.Contains(err.Error(), overwrite) {
		return errors.Join(gitops.ErrCheckoutConflict, err)
	}
	return err
}

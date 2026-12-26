package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
)

const (
	// stagedFiles includes each indexed path's mode and conflict stage.
	stagedFiles = "--stage"
	// gitlinkMode is the tree mode of a submodule.
	gitlinkMode = "160000"
	// moduleStore is where Git keeps absorbed submodule metadata.
	moduleStore = "modules"
)

// FindNestedCheckout rejects removal if the checkout contains another repository or worktree.
func (s *Service) FindNestedCheckout(ctx context.Context, root string) error {
	if s.files.IsDenied(root) || s.files.IsDenied(filepath.Join(root, dotGit)) {
		return workspace.ErrWorktreeStatusRestricted
	}
	links, err := indexedGitlinks(ctx, root)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if s.files.IsDenied(path) {
			return fmt.Errorf("%w: %q", workspace.ErrWorktreeStatusRestricted, path)
		}
		if walkErr != nil {
			return walkErr
		}
		if path == root || entry.Name() != dotGit {
			return nil
		}
		parent := filepath.Dir(path)
		// Ignore the root marker and a tracked submodule's own marker, not its working files.
		if parent != root {
			oid, indexed := links[parent]
			if !indexed {
				return &workspace.NestedCheckoutError{Path: parent}
			}
			if checkErr := s.verifySubmoduleMarker(ctx, root, parent, oid, entry); checkErr != nil {
				return checkErr
			}
		}
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
}

// indexedGitlinks reads tracked submodule commits without entering their working directories.
func indexedGitlinks(ctx context.Context, root string) (map[string]string, error) {
	out, err := gitAt(ctx, localTimeout, root, listFiles, stagedFiles, zeroTerminated, endOptions)
	if err != nil {
		return nil, err
	}
	links := make(map[string]string)
	for record := range strings.SplitSeq(out, "\x00") {
		fields, path, split := strings.Cut(record, "\t")
		stage, gitlink := strings.CutPrefix(fields, gitlinkMode+" ")
		oid, merged := strings.CutSuffix(stage, " 0")
		if split && gitlink && merged && isObjectID(oid) && fs.ValidPath(path) {
			links[filepath.Join(root, path)] = oid
		}
	}
	return links, nil
}

// verifySubmoduleMarker rejects foreign worktrees at an indexed submodule path and surfaces policy refusals.
func (s *Service) verifySubmoduleMarker(ctx context.Context, root, dir, oid string, entry fs.DirEntry) error {
	if entry.IsDir() {
		// An old-form submodule has local metadata, but it must still know the tracked gitlink commit.
		if err := s.verifyIndependentGitDir(dir, filepath.Join(dir, dotGit)); err != nil {
			return err
		}
		if _, err := resolveCommitOID(ctx, dir, oid); err != nil {
			return &workspace.NestedCheckoutError{Path: dir}
		}
		return nil
	}
	if !entry.Type().IsRegular() {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	markerPath := filepath.Join(dir, dotGit)
	marker, err := s.readCheckoutMetadata(markerPath)
	if err != nil {
		return submoduleCheckError(dir, markerPath, err)
	}
	target, ok := strings.CutPrefix(marker, gitFilePrefix)
	if !ok || target == "" {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	rawTarget := resolveRelative(dir, target)
	target, err = s.checkoutDirectory(rawTarget)
	if err != nil {
		return submoduleCheckError(dir, rawTarget, err)
	}
	gitDir, common, err := s.checkoutGitDirs(ctx, root)
	if err != nil {
		return submoduleCheckError(dir, root, err)
	}
	if !workspace.IsStrictlyInside(target, filepath.Join(gitDir, moduleStore)) &&
		!workspace.IsStrictlyInside(target, filepath.Join(common, moduleStore)) {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	return s.verifyIndependentGitDir(dir, target)
}

// submoduleCheckError maps policy refusals to status restriction and other failures to nested checkout conflicts.
func submoduleCheckError(checkoutDir, checkedPath string, err error) error {
	if hostfile.IsProtected(err) {
		return fmt.Errorf("%w: %q: %w", workspace.ErrWorktreeStatusRestricted, checkedPath, err)
	}
	return &workspace.NestedCheckoutError{Path: checkoutDir}
}

// verifyIndependentGitDir rules out linked worktree metadata and reports when policy prevents the check.
func (s *Service) verifyIndependentGitDir(checkoutDir, gitDir string) error {
	marker := filepath.Join(gitDir, commonFile)
	if s.files.IsDenied(gitDir) || s.files.IsDenied(marker) {
		return fmt.Errorf("%w: %q", workspace.ErrWorktreeStatusRestricted, gitDir)
	}
	if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
		return &workspace.NestedCheckoutError{Path: checkoutDir}
	}
	return nil
}

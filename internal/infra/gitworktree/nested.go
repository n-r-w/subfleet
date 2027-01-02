package gitworktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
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
	links, err := indexedGitlinks(ctx, root)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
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

// verifySubmoduleMarker rejects foreign worktrees at an indexed submodule path.
func (s *Service) verifySubmoduleMarker(ctx context.Context, root, dir, oid string, entry fs.DirEntry) error {
	if entry.IsDir() {
		// An old-form submodule has local metadata, but it must still know the tracked gitlink commit.
		if err := verifyIndependentGitDir(dir, filepath.Join(dir, dotGit)); err != nil {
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
		return &workspace.NestedCheckoutError{Path: dir}
	}
	target, ok := strings.CutPrefix(marker, gitFilePrefix)
	if !ok || target == "" {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	rawTarget := resolveRelative(dir, target)
	target, err = s.checkoutDirectory(rawTarget)
	if err != nil {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	gitDir, common, err := s.checkoutGitDirs(ctx, root)
	if err != nil {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	if !workspace.IsStrictlyInside(target, filepath.Join(gitDir, moduleStore)) &&
		!workspace.IsStrictlyInside(target, filepath.Join(common, moduleStore)) {
		return &workspace.NestedCheckoutError{Path: dir}
	}
	return verifyIndependentGitDir(dir, target)
}

// verifyIndependentGitDir rules out linked worktree metadata.
func verifyIndependentGitDir(checkoutDir, gitDir string) error {
	marker := filepath.Join(gitDir, commonFile)
	if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
		return &workspace.NestedCheckoutError{Path: checkoutDir}
	}
	return nil
}

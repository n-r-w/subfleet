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
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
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
			if oid, indexed := links[parent]; !indexed || !s.isSubmoduleMarker(ctx, root, parent, oid, entry) {
				return &wsuc.NestedCheckoutError{Path: parent}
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

// isSubmoduleMarker rejects a foreign worktree substituted at an indexed submodule path.
func (s *Service) isSubmoduleMarker(ctx context.Context, root, dir, oid string, entry fs.DirEntry) bool {
	if entry.IsDir() {
		// An old-form submodule has local metadata, but it must still know the tracked gitlink commit.
		if !s.isIndependentGitDir(filepath.Join(dir, dotGit)) {
			return false
		}
		_, err := resolveCommitOID(ctx, dir, oid)
		return err == nil
	}
	if !entry.Type().IsRegular() {
		return false
	}
	marker, err := readMetadata(filepath.Join(dir, dotGit))
	if err != nil {
		return false
	}
	target, ok := strings.CutPrefix(marker, gitFilePrefix)
	if !ok || target == "" {
		return false
	}
	target, err = filepath.EvalSymlinks(resolveRelative(dir, target))
	if err != nil {
		return false
	}
	gitDir, common, err := checkoutGitDirs(ctx, root)
	return err == nil && (workspace.IsStrictlyInside(target, filepath.Join(gitDir, moduleStore)) ||
		workspace.IsStrictlyInside(target, filepath.Join(common, moduleStore))) && s.isIndependentGitDir(target)
}

// isIndependentGitDir rules out linked worktree metadata even under an absorbed submodule's Git directory.
func (s *Service) isIndependentGitDir(dir string) bool {
	marker := filepath.Join(dir, commonFile)
	if s.files.IsDenied(dir) || s.files.IsDenied(marker) {
		return false
	}
	_, err := os.Lstat(marker)
	return errors.Is(err, fs.ErrNotExist)
}

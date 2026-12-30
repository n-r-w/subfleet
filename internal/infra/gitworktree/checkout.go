package gitworktree

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Git checkout markers, metadata files, and discovery flags.
const (
	dotGit                 = ".git"
	headName               = "HEAD"
	gitFilePrefix          = "gitdir: "
	commonFile             = "commondir"
	symrefPrefix           = "ref: "
	invalidReftableHead    = ".invalid"
	showTopLevel           = "--show-toplevel"
	absolutePaths          = "--path-format=absolute"
	gitDirectoryFlag       = "--absolute-git-dir"
	gitCommonDirectoryFlag = "--git-common-dir"
	gitIsBareFlag          = "--is-bare-repository"
	gitTrue                = "true"
	configCommand          = "config"
	configGet              = "--get"
	coreWorktree           = "core.worktree"
)

// ResolveMainCheckout finds the canonical main checkout even when called from a linked worktree.
func (s *Service) ResolveMainCheckout(ctx context.Context, path string) (wsuc.MainCheckoutInfo, error) {
	path, err := s.checkoutDirectory(path)
	if err != nil {
		return wsuc.MainCheckoutInfo{}, protectedCheckoutError(err)
	}
	out, err := gitAt(ctx, localTimeout, path, revParse, gitIsBareFlag)
	if err != nil {
		if outsideGit(err) {
			err = errors.Join(workspace.ErrNotGitProject, err)
		}
		return wsuc.MainCheckoutInfo{}, err
	}
	if stripLineEnding(out) == gitTrue {
		return wsuc.MainCheckoutInfo{}, workspace.ErrBareRepositoryUnsupported
	}
	gitDir, common, err := s.checkoutGitDirs(ctx, path)
	if err != nil {
		return wsuc.MainCheckoutInfo{}, protectedCheckoutError(err)
	}
	root, err := s.mainRoot(ctx, path, gitDir, common)
	if err != nil {
		return wsuc.MainCheckoutInfo{}, protectedCheckoutError(err)
	}
	return wsuc.MainCheckoutInfo{
		RootPath:     root,
		GitCommonDir: common,
		Name:         filepath.Base(root),
	}, nil
}

// mainRoot locates the worktree directory rather than the repository metadata directory.
func (s *Service) mainRoot(ctx context.Context, path, gitDir, common string) (string, error) {
	if gitDir == common {
		out, err := gitAt(ctx, localTimeout, path, revParse, showTopLevel)
		if err != nil {
			return "", err
		}
		return s.checkoutDirectory(stripLineEnding(out))
	}
	entries, err := s.ListLinkedWorktrees(ctx, path)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", errors.New("no main checkout reported by Git")
	}
	if entries[0].Bare {
		return "", workspace.ErrBareRepositoryUnsupported
	}
	root, err := s.checkoutDirectory(entries[0].Path)
	if err != nil || root != common {
		return root, err
	}
	// Separate metadata can appear as Git's first worktree entry even though it is not a checkout.
	out, err := gitAt(ctx, localTimeout, path, configCommand, configGet, coreWorktree)
	if gitExit(err, 1) || err == nil && stripLineEnding(out) == "" {
		return "", workspace.ErrMainCheckoutUnknown
	}
	if err != nil {
		return "", err
	}
	root, err = s.checkoutDirectory(resolveRelative(common, stripLineEnding(out)))
	if err == nil && root == common {
		return "", errors.New("configured main checkout points to the Git metadata directory")
	}
	return root, err
}

// checkoutGitDirs queries each Git directory separately and resolves it under host policy.
func (s *Service) checkoutGitDirs(ctx context.Context, path string) (gitDir, common string, err error) {
	out, err := gitAt(ctx, localTimeout, path, revParse, gitDirectoryFlag)
	if err != nil {
		return "", "", err
	}
	gitDir, err = s.checkoutDirectory(stripLineEnding(out))
	if err != nil {
		return "", "", err
	}
	out, err = gitAt(ctx, localTimeout, path, revParse, absolutePaths, gitCommonDirectoryFlag)
	if err != nil {
		return "", "", err
	}
	common, err = s.checkoutDirectory(stripLineEnding(out))
	return gitDir, common, err
}

// InspectCheckout reads live checkout identity and HEAD, without invoking Git in the common case.
func (s *Service) InspectCheckout(
	ctx context.Context,
	physicalCWD string,
) (workspace.CheckoutInfo, error) {
	info, err := s.inspectCheckout(ctx, physicalCWD, nil)
	if err != nil {
		return workspace.CheckoutInfo{}, protectedCheckoutError(err)
	}
	return info, nil
}

// InspectVerifiedCheckout verifies the marker root without discarding discovery errors.
func (s *Service) InspectVerifiedCheckout(ctx context.Context, physicalDir string) (workspace.CheckoutInfo, error) {
	info, err := s.InspectCheckout(ctx, physicalDir)
	if err != nil || info.GitCommonDir.IsNone() || info.MissingOnDisk {
		return info, err
	}
	err = s.verifyCheckoutTopLevel(ctx, physicalDir, info.Root)
	if err == nil {
		return info, nil
	}
	const notWorkTree = "fatal: this operation must be run in a work tree"
	if outsideGit(err) || gitExit(err, gitFatalExit) && strings.Contains(err.Error(), notWorkTree) {
		err = errors.Join(workspace.ErrWorktreeNotFound, err)
	}
	return workspace.CheckoutInfo{}, protectedCheckoutError(err)
}

// InspectLiveCheckout confirms that Git still uses the marker root discovered from cwd.
func (s *Service) InspectLiveCheckout(ctx context.Context, cwd string) (workspace.CheckoutInfo, error) {
	info, err := s.InspectCheckout(ctx, cwd)
	if err == nil && info.GitCommonDir.IsSome() && !info.MissingOnDisk {
		err = s.verifyCheckoutTopLevel(ctx, cwd, info.Root)
	}
	if err != nil {
		if ctx.Err() != nil {
			return workspace.CheckoutInfo{}, ctx.Err()
		}
		slog.DebugContext(ctx, "verify live checkout", "error", err, "cwd", cwd)
		return workspace.UnavailableCheckout(), nil
	}
	return info, nil
}

// verifyCheckoutTopLevel checks Git's effective root without assuming cwd is the root.
func (s *Service) verifyCheckoutTopLevel(ctx context.Context, cwd, root string) error {
	out, err := gitAt(ctx, localTimeout, cwd, revParse, showTopLevel)
	if err != nil {
		return err
	}
	actual, err := s.checkoutDirectory(stripLineEnding(out))
	if err != nil {
		return err
	}
	if actual != root {
		return workspace.ErrWorktreeNotFound
	}
	return nil
}

// protectedCheckoutError classifies policy refusals for workspace callers while preserving their cause.
func protectedCheckoutError(err error) error {
	if hostfile.IsProtected(err) {
		return errors.Join(workspace.ErrWorkingDirectoryProtected, err)
	}
	return err
}

// InspectCheckouts returns observations aligned with paths, sharing checkout metadata reads within the call.
func (s *Service) InspectCheckouts(
	ctx context.Context,
	paths []string,
) ([]workspace.CheckoutInfo, error) {
	observations := make([]workspace.CheckoutInfo, 0, len(paths))
	roots := make(map[string]workspace.CheckoutInfo)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := s.inspectCheckout(ctx, path, roots)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			slog.DebugContext(ctx, "inspect checkout", "path", path, "error", err)
			info = workspace.UnavailableCheckout()
		}
		observations = append(observations, info)
	}
	return observations, nil
}

// inspectCheckout verifies the exact working directory before discovering its nearest checkout marker.
func (s *Service) inspectCheckout(
	ctx context.Context,
	physicalCWD string,
	roots map[string]workspace.CheckoutInfo,
) (workspace.CheckoutInfo, error) {
	if err := ctx.Err(); err != nil {
		return workspace.CheckoutInfo{}, err
	}
	dir, info, err := s.files.ResolvePath(physicalCWD)
	if errors.Is(err, os.ErrNotExist) {
		return workspace.UnavailableCheckout(), nil
	}
	if err != nil {
		return workspace.CheckoutInfo{}, err
	}
	if !info.IsDir() {
		return workspace.CheckoutInfo{}, fmt.Errorf("checkout path %q is not a directory", physicalCWD)
	}
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return workspace.CheckoutInfo{}, ctxErr
		}
		marker := filepath.Join(dir, dotGit)
		if s.files.IsDenied(marker) {
			return workspace.CheckoutInfo{}, workspace.ErrWorkingDirectoryProtected
		}
		entry, statErr := os.Lstat(marker)
		if statErr == nil {
			checkout, inspectErr := s.markedCheckout(ctx, dir, entry, roots)
			// An empty or unrelated .git directory is not a checkout if Git rejects discovery too.
			if outsideGit(inspectErr) && !errors.Is(inspectErr, os.ErrPermission) {
				return workspace.CheckoutInfo{}, nil
			}
			return checkout, inspectErr
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return workspace.CheckoutInfo{}, statErr
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return workspace.CheckoutInfo{}, nil
		}
		dir = parent
	}
}

// outsideGit recognizes failed repository discovery without masking invalid gitfile targets.
func outsideGit(err error) bool {
	const discoveryFailure = "fatal: not a git repository ("
	return gitExit(err, gitFatalExit) && strings.Contains(err.Error(), discoveryFailure)
}

// markedCheckout observes the nearest marker and identifies links by Git's distinct metadata directories.
func (s *Service) markedCheckout(
	ctx context.Context,
	root string,
	entry os.FileInfo,
	roots map[string]workspace.CheckoutInfo,
) (workspace.CheckoutInfo, error) {
	if observation, ok := roots[root]; ok {
		return observation, nil
	}
	gitDir, common, traversal, err := s.metadataFromMarker(root, entry)
	if hostfile.IsProtected(err) {
		return workspace.CheckoutInfo{}, err
	}
	if err != nil {
		gitDir, common, err = s.checkoutGitDirs(ctx, root)
		if err != nil {
			return workspace.CheckoutInfo{}, err
		}
		traversal = gitDir
	}
	branch, oid, detached, err := s.checkoutHEAD(ctx, root, traversal)
	if err != nil {
		return workspace.CheckoutInfo{}, err
	}
	observation := workspace.CheckoutInfo{
		Root:          root,
		GitCommonDir:  mo.Some(common),
		Branch:        branch,
		HeadOID:       oid,
		IsLinked:      gitDir != common,
		Detached:      detached,
		Bare:          false,
		MissingOnDisk: false,
	}
	if roots != nil {
		roots[root] = observation
	}
	return observation, nil
}

// metadataFromMarker obtains canonical identity but retains the original traversal for metadata reads.
func (s *Service) metadataFromMarker(root string, entry os.FileInfo) (gitDir, common, traversal string, err error) {
	marker := filepath.Join(root, dotGit)
	markerPath := marker
	if entry.Mode()&os.ModeSymlink != 0 {
		markerPath, entry, err = s.files.ResolvePath(marker)
		if err != nil {
			return "", "", "", err
		}
	}
	gitDir, traversal = markerPath, marker
	if !entry.IsDir() {
		if !entry.Mode().IsRegular() {
			return "", "", "", errors.New("unrecognized Git metadata marker")
		}
		out, readErr := readMetadata(markerPath)
		if readErr != nil {
			return "", "", "", readErr
		}
		target, ok := strings.CutPrefix(out, gitFilePrefix)
		if !ok || target == "" {
			return "", "", "", errors.New("invalid gitfile pointer")
		}
		traversal = resolveRelative(root, target)
		gitDir, err = s.checkoutDirectory(traversal)
		if err != nil {
			return "", "", "", err
		}
	}
	relative, err := s.readCheckoutMetadata(resolveRelative(traversal, commonFile))
	if errors.Is(err, os.ErrNotExist) {
		return gitDir, gitDir, traversal, nil
	}
	if err != nil {
		return "", "", "", err
	}
	common, err = s.checkoutDirectory(resolveRelative(traversal, relative))
	return gitDir, common, traversal, err
}

// checkoutDirectory resolves Git metadata and checkout directories under the shared host policy.
func (s *Service) checkoutDirectory(path string) (string, error) {
	physical, info, err := s.files.ResolvePath(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("repository path %q is not a directory", physical)
	}
	return physical, nil
}

// readCheckoutMetadata resolves all aliases under host policy before reading a metadata file.
func (s *Service) readCheckoutMetadata(path string) (string, error) {
	physical, _, err := s.files.ResolvePath(path)
	if err != nil {
		return "", err
	}
	return readMetadata(physical)
}

// checkoutHEAD reads ordinary loose HEAD pointers, deferring only non-policy failures to Git.
func (s *Service) checkoutHEAD(ctx context.Context, root, traversal string) (
	branch, oid mo.Option[string], detached bool, err error,
) {
	head, readErr := s.readCheckoutMetadata(resolveRelative(traversal, headName))
	if hostfile.IsProtected(readErr) {
		return mo.None[string](), mo.None[string](), false, readErr
	}
	if readErr == nil {
		if name, ok := strings.CutPrefix(
			head,
			symrefPrefix+localRefPrefix,
		); ok && name != "" &&
			name != invalidReftableHead {
			return mo.Some(name), mo.None[string](), false, nil
		}
		if isObjectID(head) {
			return mo.None[string](), mo.Some(head), true, nil
		}
	}
	const quiet, short = "--quiet", "--short"
	out, err := gitAt(ctx, localTimeout, root, symbolicRef, quiet, short, headName)
	if err == nil {
		return mo.Some(stripLineEnding(out)), mo.None[string](), false, nil
	}
	if !gitExit(err, 1) {
		return mo.None[string](), mo.None[string](), false, errors.Join(readErr, err)
	}
	commit, err := resolveCommitOID(ctx, root, headName)
	if err != nil {
		return mo.None[string](), mo.None[string](), false, err
	}
	return mo.None[string](), mo.Some(commit), true, nil
}

// readMetadata reads a Git-owned pointer and removes its line terminator.
func readMetadata(path string) (string, error) {
	//nolint:gosec // G304: reads Git marker and pointer files in the local checkout.
	data, err := os.ReadFile(path)
	return strings.TrimSuffix(stripLineEnding(string(data)), "\r"), err
}

// resolveRelative anchors a Git metadata pointer against its containing directory.
func resolveRelative(dir, pointer string) string {
	if filepath.IsAbs(pointer) {
		return pointer
	}
	// Keep parent segments until symlinks have been resolved, as the kernel does.
	return dir + string(filepath.Separator) + pointer
}

// physicalDirectory canonicalizes symlinks and requires an existing directory.
func physicalDirectory(path string) (string, error) {
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(actual)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("repository path %q is not a directory", actual)
	}
	return actual, nil
}

// isObjectID recognizes the full hexadecimal object IDs of both Git hash formats.
func isObjectID(value string) bool {
	const sha1Length, sha256Length = 40, 64
	if len(value) != sha1Length && len(value) != sha256Length {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

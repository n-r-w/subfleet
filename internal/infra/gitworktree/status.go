package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Status arguments and porcelain v2 record types.
const (
	statusCommand        = "status"
	porcelainV2          = "--porcelain=v2"
	statusBranch         = "--branch"
	untrackedAll         = "--untracked-files=all"
	ignoredMatching      = "--ignored=matching"
	ignoreNoSubmodules   = "--ignore-submodules=none"
	listFiles            = "ls-files"
	cachedFiles          = "--cached"
	statusHeadPrefix     = "# branch.head "
	statusOIDPrefix      = "# branch.oid "
	statusUpstreamPrefix = "# branch.upstream "
	statusDetached       = "(detached)"
	ordinaryStatus       = "1"
	renameStatus         = "2"
	unmergedStatus       = "u"
	untrackedStatus      = "?"
	ignoredStatus        = "!"
)

// StatusParams identifies the checkout and its recorded starting ref.
type StatusParams struct {
	// RepoRoot is the main checkout used for repository-wide facts.
	RepoRoot string
	// WorktreePath is the checkout being inspected.
	WorktreePath string
	// BaseRef is the optional recorded starting ref.
	BaseRef mo.Option[string]
}

// InspectWorktreeStatus proves cleanliness and describes the live branch and commit risks.
func (s *Service) InspectWorktreeStatus(ctx context.Context, params StatusParams) (workspace.WorktreeGitStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, localTimeout)
	defer cancel()
	root, err := physicalDirectory(params.WorktreePath)
	if err != nil {
		return workspace.WorktreeGitStatus{}, err
	}
	if root != params.WorktreePath || s.files.IsDenied(root) {
		return workspace.WorktreeGitStatus{}, workspace.ErrWorktreeStatusRestricted
	}
	if indexErr := s.checkStatusIndex(ctx, root); indexErr != nil {
		return workspace.WorktreeGitStatus{}, indexErr
	}
	out, err := gitAt(ctx, localTimeout, root, statusCommand, porcelainV2, zeroTerminated, statusBranch,
		untrackedAll, ignoredMatching, ignoreNoSubmodules, endOptions)
	if err != nil {
		return workspace.WorktreeGitStatus{}, err
	}
	status, hasUpstream, err := s.parseStatus(root, out)
	if err != nil {
		return workspace.WorktreeGitStatus{}, err
	}
	entries, err := s.ListLinkedWorktrees(ctx, params.RepoRoot)
	if err != nil {
		return workspace.WorktreeGitStatus{}, err
	}
	listedPath, found := lockedCheckout(&status, entries, root)
	if !found {
		return workspace.WorktreeGitStatus{}, workspace.ErrWorktreeNotFound
	}
	if commitErr := readCommitStatus(ctx, params, &status, entries, listedPath, hasUpstream); commitErr != nil {
		return workspace.WorktreeGitStatus{}, commitErr
	}
	return status, nil
}

// checkStatusIndex prevents Git clean filters from reading denied tracked files during status.
func (s *Service) checkStatusIndex(ctx context.Context, root string) error {
	out, err := gitAt(ctx, localTimeout, root, listFiles, zeroTerminated, cachedFiles, endOptions)
	if err != nil {
		return err
	}
	for path := range strings.SplitSeq(out, "\x00") {
		if path != "" && s.statusPathDenied(root, path) {
			return workspace.ErrWorktreeStatusRestricted
		}
	}
	return nil
}

// statusPathDenied validates the Git-relative name before applying the shared lexical path policy.
func (s *Service) statusPathDenied(root, path string) bool {
	path = strings.TrimSuffix(path, "/")
	return !fs.ValidPath(path) || path == "." || s.files.IsDenied(filepath.Join(root, path))
}

// parseStatus collects checkout metadata and status counters from one NUL-delimited stream.
func (s *Service) parseStatus(root, raw string) (workspace.WorktreeGitStatus, bool, error) {
	var status workspace.WorktreeGitStatus
	var hasUpstream bool
	for raw != "" {
		var record string
		record, raw, _ = strings.Cut(raw, "\x00")
		switch {
		case strings.HasPrefix(record, statusOIDPrefix):
			oid := strings.TrimPrefix(record, statusOIDPrefix)
			status.HeadOID = mo.TupleToOption(oid, isObjectID(oid))
		case strings.HasPrefix(record, statusHeadPrefix):
			name := strings.TrimPrefix(record, statusHeadPrefix)
			status.Detached = name == statusDetached
			status.Branch = mo.TupleToOption(name, name != "" && !status.Detached)
		case strings.HasPrefix(record, statusUpstreamPrefix):
			hasUpstream = true
		case strings.HasPrefix(record, "# "):
			// Additional porcelain headers are forward-compatible.
		default:
			if err := s.addStatusRecord(root, record, &raw, &status); err != nil {
				return workspace.WorktreeGitStatus{}, false, err
			}
		}
	}
	if !status.Detached && status.Branch.IsNone() {
		return workspace.WorktreeGitStatus{}, false, errors.New("missing HEAD in Git status")
	}
	return status, hasUpstream, nil
}

// addStatusRecord accounts for each file once and rejects protected names, including rename sources.
func (s *Service) addStatusRecord(root, record string, remaining *string, status *workspace.WorktreeGitStatus) error {
	kind, path, ok := strings.Cut(record, " ")
	if !ok {
		return errors.New("malformed Git status record")
	}
	if kind == untrackedStatus || kind == ignoredStatus {
		if s.statusPathDenied(root, path) {
			return workspace.ErrWorktreeStatusRestricted
		}
		if kind == untrackedStatus {
			status.UntrackedCount++
		} else {
			status.IgnoredPresent = true
		}
		return nil
	}
	const ordinaryFields, renameFields, conflictFields = 9, 10, 11
	counts := map[string]int{ordinaryStatus: ordinaryFields, renameStatus: renameFields, unmergedStatus: conflictFields}
	count := counts[kind]
	if count == 0 {
		return fmt.Errorf("unknown Git status kind %q", kind)
	}
	fields := strings.SplitN(record, " ", count)
	if len(fields) != count || len(fields[1]) != 2 || len(fields[2]) != 4 {
		return errors.New("malformed Git tracked status record")
	}
	if s.statusPathDenied(root, fields[count-1]) {
		return workspace.ErrWorktreeStatusRestricted
	}
	if kind == renameStatus {
		source, rest, found := strings.Cut(*remaining, "\x00")
		if !found {
			return errors.New("missing rename source in Git status")
		}
		if s.statusPathDenied(root, source) {
			return workspace.ErrWorktreeStatusRestricted
		}
		*remaining = rest
	}
	applyTrackedStatus(status, kind, fields[1], fields[2])
	return nil
}

// applyTrackedStatus separates dirty submodule contents from a changed tracked gitlink.
func applyTrackedStatus(status *workspace.WorktreeGitStatus, kind, xy, sub string) {
	const submoduleTag, unchangedField = 'S', '.'
	if sub[0] != submoduleTag || kind == unmergedStatus || xy[0] != unchangedField || sub[1] != unchangedField {
		status.ModifiedCount++
	}
	if sub[0] == submoduleTag && (sub[2] != unchangedField || sub[3] != unchangedField) {
		status.DirtySubmodules = true
	}
}

// lockedCheckout applies the lock flag and returns the matching raw inventory path.
func lockedCheckout(
	status *workspace.WorktreeGitStatus,
	entries []workspace.LinkedWorktreeEntry,
	root string,
) (string, bool) {
	for _, entry := range entries {
		path := entry.Path
		if path != root && !entry.Bare && !entry.Prunable {
			path, _ = physicalDirectory(path)
		}
		if path == root {
			status.Locked = entry.Locked
			return entry.Path, true
		}
	}
	return "", false
}

// readCommitStatus evaluates reachability and delegates attached-branch policy to one decision path.
func readCommitStatus(ctx context.Context, params StatusParams, status *workspace.WorktreeGitStatus,
	entries []workspace.LinkedWorktreeEntry, listedPath string, hasUpstream bool,
) error {
	oid, ok := status.HeadOID.Get()
	if !ok {
		return nil
	}
	if status.Detached {
		const contains = "--contains="
		out, err := gitAt(
			ctx,
			localTimeout,
			params.RepoRoot,
			forEachRef,
			refNameFormat,
			contains+oid,
			localRefPrefix,
			remoteRefPrefix,
		)
		status.DetachedUnreferencedCommits = out == "" && err == nil
		return err
	}
	branch, ok := status.Branch.Get()
	if !ok {
		return nil
	}
	remote, defaultRef, err := readStatusDefault(ctx, params.RepoRoot)
	if err != nil {
		return err
	}
	status.UnpushedCount, err = unpushedCount(ctx, params.WorktreePath, defaultRef, remote, oid, hasUpstream)
	if err != nil {
		return err
	}
	target, err := distinctMergeTarget(
		ctx,
		params.WorktreePath,
		localRefPrefix+branch,
		params.BaseRef.OrEmpty(),
		defaultRef,
	)
	if err != nil || target == "" {
		return err
	}
	const mergeBase, isAncestor = "merge-base", "--is-ancestor"
	_, err = gitAt(ctx, localTimeout, params.WorktreePath, mergeBase, isAncestor, oid, target)
	if err != nil && !gitExit(err, 1) {
		return err
	}
	status.Merged = err == nil
	status.CanDeleteBranch = workspace.CanDeleteBranch(branch, defaultBranchName(defaultRef, remote), status.Merged,
		branchOccupied(entries, branch, listedPath))
	return nil
}

// readStatusDefault obtains only ref names before applying the same default policy as ListRefs.
func readStatusDefault(ctx context.Context, root string) (remote, ref string, err error) {
	remotes, err := listRemotes(ctx, root)
	if err != nil {
		return "", "", err
	}
	remote = preferredRemote(remotes)
	out, err := gitAt(ctx, localTimeout, root, forEachRef, refNameFormat, localRefPrefix, remoteRefPrefix)
	if err != nil {
		return "", "", err
	}
	names := make(map[string]struct{})
	for name := range strings.SplitSeq(stripLineEnding(out), "\n") {
		if name != "" {
			names[name] = struct{}{}
		}
	}
	ref, err = authoritativeDefault(ctx, root, remote, names)
	return remote, ref, err
}

// distinctMergeTarget resolves the recorded ref first, then the authoritative default, without self-comparisons.
func distinctMergeTarget(ctx context.Context, dir, current, baseRef, defaultRef string) (string, error) {
	target, err := recordedMergeTarget(ctx, dir, current, baseRef)
	if target != "" || err != nil {
		return target, err
	}
	if defaultRef == current {
		return "", nil
	}
	return defaultRef, nil
}

// recordedMergeTarget accepts the recorded base only when it names a distinct, existing commit ref.
func recordedMergeTarget(ctx context.Context, dir, current, baseRef string) (string, error) {
	const fullSymbolicName = "--symbolic-full-name"
	if baseRef == "" || baseRef == current {
		return "", nil
	}
	out, err := gitAt(ctx, localTimeout, dir, revParse, fullSymbolicName, verifyRevision, endRevisionOptions, baseRef)
	if gitExit(err, gitFatalExit) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	target := stripLineEnding(out)
	if target == "" || target == current {
		return "", nil
	}
	if _, err = resolveCommitOID(ctx, dir, target); gitExit(err, gitFatalExit) {
		return "", nil
	}
	return target, err
}

// unpushedCount compares against a live upstream, or the authoritative remote default when available.
func unpushedCount(ctx context.Context, dir, defaultRef, remote, oid string, hasUpstream bool) (mo.Option[int], error) {
	const upstream, revList, countFlag, rangeSeparator = "@{upstream}", "rev-list", "--count", ".."
	var reference string
	if hasUpstream {
		upstreamOID, err := resolveCommitOID(ctx, dir, upstream)
		if err != nil && !gitExit(err, gitFatalExit) {
			return mo.None[int](), err
		}
		reference = upstreamOID
	}
	if reference == "" && remote != "" {
		reference = defaultRef
	}
	if reference == "" {
		return mo.None[int](), nil
	}
	out, err := gitAt(ctx, localTimeout, dir, revList, countFlag, endRevisionOptions, reference+rangeSeparator+oid)
	if err != nil {
		return mo.None[int](), err
	}
	count, err := strconv.Atoi(stripLineEnding(out))
	if err != nil {
		return mo.None[int](), fmt.Errorf("invalid Git unpushed count: %w", err)
	}
	return mo.Some(count), nil
}

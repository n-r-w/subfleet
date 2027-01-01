package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Ref discovery subcommands, formats, and conventional defaults.
const (
	forEachRef       = "for-each-ref"
	refNameFormat    = "--format=%(refname)"
	refDetailsFormat = "--format=%(refname)%00%(objectname)%00%(upstream:short)%00" +
		"%(upstream:track,nobracket)%00%(committerdate:unix)%00%(symref)%00" +
		"%(upstream)%00%(upstream:remotename)%00%(upstream:remoteref)"
	remoteCommand  = "remote"
	originRemote   = "origin"
	mainBranch     = "main"
	masterBranch   = "master"
	commitSuffix   = "^{commit}"
	verifyRevision = "--verify"
	shortRef       = "--short"
	quietRef       = "--quiet"
)

// TrackingRef identifies the configured source and local tracking destination for a branch.
type TrackingRef struct {
	Ref    string // Full local tracking ref, when mapped by a fetch refspec.
	Remote string // Configured source remote; dot means the local repository.
	Branch string // Branch in the source repository.
}

// RefObservation holds local ref and remote configuration facts, without worktree inventory or network I/O.
type RefObservation struct {
	LocalDefaultRef  mo.Option[string]      // Local comparison default, when observed.
	RemoteDefaultRef mo.Option[string]      // Remote comparison default, when observed.
	Remotes          []string               // Configured remotes in deterministic order.
	DefaultRemote    mo.Option[string]      // Preferred configured remote.
	DefaultRef       mo.Option[string]      // Authoritative default, when known.
	Local            []workspace.GitRef     // Local branch tips.
	Remote           []workspace.GitRef     // Remote-tracking tips.
	Tracking         map[string]TrackingRef // Tracking configuration keyed by full local branch ref.
}

// ObserveRefs reads branch tips, tracking facts, and the authoritative default from local Git state.
func (*Service) ObserveRefs(ctx context.Context, repoRoot string) (RefObservation, error) {
	remotes, err := listRemotes(ctx, repoRoot)
	if err != nil {
		return RefObservation{}, err
	}
	out, err := gitAt(ctx, localTimeout, repoRoot, forEachRef, refDetailsFormat, localRefPrefix, remoteRefPrefix)
	if err != nil {
		return RefObservation{}, err
	}
	specs, err := readFetchSpecs(ctx, repoRoot, remotes)
	if err != nil {
		return RefObservation{}, err
	}
	refs := RefObservation{
		LocalDefaultRef:  mo.None[string](),
		RemoteDefaultRef: mo.None[string](),
		Remotes:          remotes,
		DefaultRemote:    mo.EmptyableToOption(preferredRemote(remotes)),
		DefaultRef:       mo.None[string](),
		Local:            nil,
		Remote:           nil,
		Tracking:         make(map[string]TrackingRef),
	}
	names, err := readDetails(&refs, out, specs)
	if err != nil {
		return RefObservation{}, err
	}
	preferred, err := authoritativeDefault(ctx, repoRoot, refs.DefaultRemote.OrEmpty(), names)
	refs.DefaultRef = mo.EmptyableToOption(preferred)
	if err != nil {
		return refs, err
	}
	if remote, ok := refs.DefaultRemote.Get(); ok && preferred != "" {
		refs.RemoteDefaultRef = refs.DefaultRef
		refs.LocalDefaultRef = matchingLocalDefault(preferred, remote, names)
	} else {
		local, localErr := authoritativeDefault(ctx, repoRoot, "", names)
		if localErr != nil {
			return refs, localErr
		}
		refs.LocalDefaultRef = mo.EmptyableToOption(local)
	}
	return refs, nil
}

// ListRefs returns branch tips, tracking facts, the default ref, and Git's worktree inventory.
func (s *Service) ListRefs(ctx context.Context, repoRoot string) (wsuc.RawGitRefs, error) {
	observed, err := s.ObserveRefs(ctx, repoRoot)
	if err != nil {
		return wsuc.RawGitRefs{}, err
	}
	defaultBranch := defaultBranchName(observed.DefaultRef.OrEmpty(), observed.DefaultRemote.OrEmpty())
	refs := wsuc.RawGitRefs{
		Remotes:       observed.Remotes,
		DefaultRemote: observed.DefaultRemote,
		DefaultRef:    observed.DefaultRef,
		DefaultBranch: mo.EmptyableToOption(defaultBranch),
		PickerDefault: observed.DefaultRef,
		Local:         observed.Local,
		Remote:        observed.Remote,
		Worktrees:     nil,
	}
	refs.Worktrees, err = s.ListLinkedWorktrees(ctx, repoRoot)
	if err != nil {
		return wsuc.RawGitRefs{}, err
	}
	if refs.PickerDefault.IsNone() && refs.DefaultRemote.IsNone() && len(refs.Worktrees) > 0 {
		if branch, ok := refs.Worktrees[0].Branch.Get(); ok {
			if slices.ContainsFunc(refs.Local, func(ref workspace.GitRef) bool { return ref.LocalBranch == branch }) {
				refs.PickerDefault = mo.Some(localRefPrefix + branch)
			}
		}
	}
	return refs, nil
}

// readDetails fills the lists of branch choices and records all known full ref names.
func readDetails(r *RefObservation, out string, specs map[string][]string) (map[string]struct{}, error) {
	names := make(map[string]struct{})
	for line := range strings.SplitSeq(stripLineEnding(out), "\n") {
		if line == "" {
			continue
		}
		const trackingColumns = 3
		fields := strings.Split(line, "\x00")
		if len(fields) < trackingColumns {
			return nil, errors.New("malformed Git ref tracking record")
		}
		tracking := fields[len(fields)-trackingColumns:]
		ref, symbolic, err := parseRef(strings.Join(fields[:len(fields)-trackingColumns], "\x00"))
		if err != nil {
			return nil, err
		}
		names[ref.Ref] = struct{}{}
		if strings.HasPrefix(ref.Ref, localRefPrefix) {
			r.Local = append(r.Local, ref)
			if tracking[0] != "" || tracking[1] != "" || tracking[2] != "" {
				r.Tracking[ref.Ref] = TrackingRef{
					Ref:    tracking[0],
					Remote: tracking[1],
					Branch: strings.TrimPrefix(tracking[2], localRefPrefix),
				}
			}
		} else if !symbolic || !strings.HasSuffix(ref.Ref, "/"+headName) {
			remote, branch := matchFetchSource(ref.Ref, specs)
			ref.Remote, ref.LocalBranch = mo.EmptyableToOption(remote), branch
			r.Remote = append(r.Remote, ref)
		}
	}
	return names, nil
}

// parseRef decodes one for-each-ref record and preserves missing tracking counts.
func parseRef(line string) (workspace.GitRef, bool, error) {
	const fieldCount = 6
	fields := strings.Split(line, "\x00")
	if len(fields) != fieldCount {
		return workspace.GitRef{}, false, errors.New("malformed Git ref record")
	}
	fullName := fields[0]
	oid, upstream, tracking := fields[1], fields[2], fields[3]
	timestamp, symref := fields[4], fields[5]
	var committedAt time.Time
	if timestamp != "" {
		seconds, parseErr := strconv.ParseInt(timestamp, 10, 64)
		if parseErr != nil {
			return workspace.GitRef{}, false, fmt.Errorf("invalid Git committer timestamp: %w", parseErr)
		}
		committedAt = time.Unix(seconds, 0).UTC()
	}
	localBranch, local := strings.CutPrefix(fullName, localRefPrefix)
	name := localBranch
	if !local {
		localBranch = ""
		name = strings.TrimPrefix(fullName, remoteRefPrefix)
	}
	ahead, behind, err := parseTracking(tracking, upstream != "")
	if err != nil {
		return workspace.GitRef{}, false, err
	}
	return workspace.GitRef{
		Ref:         fullName,
		Name:        name,
		LocalBranch: localBranch,
		OID:         oid,
		Remote:      mo.None[string](),
		Upstream:    mo.EmptyableToOption(upstream),
		Behind:      behind,
		Ahead:       ahead,
		CommittedAt: committedAt,
	}, symref != "", nil
}

// parseTracking distinguishes equal branches, divergent branches and unavailable upstreams.
func parseTracking(raw string, hasUpstream bool) (ahead, behind mo.Option[int], err error) {
	const gone, aheadKey, behindKey, separator = "gone", "ahead ", "behind ", ", "
	if !hasUpstream || raw == gone {
		return ahead, behind, nil
	}
	ahead, behind = mo.Some(0), mo.Some(0)
	if raw == "" {
		return ahead, behind, nil
	}
	for part := range strings.SplitSeq(raw, separator) {
		switch {
		case strings.HasPrefix(part, aheadKey):
			count, parseErr := strconv.Atoi(strings.TrimPrefix(part, aheadKey))
			if parseErr != nil {
				return mo.None[int](), mo.None[int](), parseErr
			}
			ahead = mo.Some(count)
		case strings.HasPrefix(part, behindKey):
			count, parseErr := strconv.Atoi(strings.TrimPrefix(part, behindKey))
			if parseErr != nil {
				return mo.None[int](), mo.None[int](), parseErr
			}
			behind = mo.Some(count)
		default:
			return mo.None[int](), mo.None[int](), fmt.Errorf("unexpected Git tracking count %q", part)
		}
	}
	return ahead, behind, nil
}

// listRemotes returns Git's configured remote names in deterministic order.
func listRemotes(ctx context.Context, root string) ([]string, error) {
	out, err := gitAt(ctx, localTimeout, root, remoteCommand)
	if err != nil || out == "" {
		return nil, err
	}
	remotes := strings.Split(stripLineEnding(out), "\n")
	slices.Sort(remotes)
	return remotes, nil
}

// preferredRemote selects origin, or the first sorted remote if origin does not exist.
func preferredRemote(remotes []string) string {
	if slices.Contains(remotes, originRemote) {
		return originRemote
	}
	if len(remotes) > 0 {
		return remotes[0]
	}
	return ""
}

// authoritativeDefault selects only Git's symbolic default or an existing conventional default.
func authoritativeDefault(ctx context.Context, root, remote string, names map[string]struct{}) (string, error) {
	prefix := localRefPrefix
	if remote != "" {
		prefix = remoteRefPrefix + remote + "/"
		ref, err := remoteHEAD(ctx, root, prefix, names)
		if ref != "" || err != nil {
			return ref, err
		}
	}
	for _, name := range []string{mainBranch, masterBranch} {
		if _, ok := names[prefix+name]; ok {
			return prefix + name, nil
		}
	}
	return "", nil
}

// remoteHEAD resolves an existing symbolic default within the preferred remote's ref namespace.
func remoteHEAD(ctx context.Context, root, prefix string, names map[string]struct{}) (string, error) {
	out, err := gitAt(ctx, localTimeout, root, symbolicRef, quietRef, shortRef, prefix+headName)
	if gitExit(err, 1) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	short := stripLineEnding(out)
	const refsPrefix = "refs/"
	for _, full := range []string{remoteRefPrefix + short, refsPrefix + short, short} {
		if _, ok := names[full]; ok && strings.HasPrefix(full, prefix) && full != prefix+headName {
			return full, nil
		}
	}
	return "", nil
}

// matchingLocalDefault finds only the local counterpart of an observed remote default.
func matchingLocalDefault(ref, remote string, names map[string]struct{}) mo.Option[string] {
	local := localRefPrefix + defaultBranchName(ref, remote)
	_, exists := names[local]
	return mo.TupleToOption(local, exists)
}

// defaultBranchName maps the authoritative default ref to its corresponding short branch name.
func defaultBranchName(ref, remote string) string {
	if remote == "" {
		return strings.TrimPrefix(ref, localRefPrefix)
	}
	return strings.TrimPrefix(ref, remoteRefPrefix+remote+"/")
}

// FetchRemote refreshes one remote within the remote fetch time budget.
func (*Service) FetchRemote(ctx context.Context, repoRoot, remote string) error {
	const fetch, prune = "fetch", "--prune"
	_, err := runGitCommand(ctx, fetchTimeout, []string{gitChangeDirectory, repoRoot},
		[]string{fetch, prune, endOptions, remote}, nil, false)
	return err
}

// CheckRefFormat accepts literal short branch names validated by Git.
func (*Service) CheckRefFormat(ctx context.Context, branch string) error {
	const checkFormat, branchOption = "check-ref-format", "--branch"
	if branch == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("%w: invalid branch name %q", workspace.ErrInvalidRequest, branch)
	}
	// Git 2.53 rejects a -- separator when --branch is used.
	out, err := gitAt(ctx, localTimeout, "", checkFormat, branchOption, branch)
	if err == nil && stripLineEnding(out) != branch {
		return fmt.Errorf("%w: branch name %q is not literal", workspace.ErrInvalidRequest, branch)
	}
	const invalidBranchDiagnostic = " is not a valid branch name"
	if gitExit(err, gitFatalExit) && strings.Contains(err.Error(), invalidBranchDiagnostic) {
		return errors.Join(workspace.ErrInvalidRequest, err)
	}
	return err
}

// ResolveCommitOID resolves a non-empty revision to its full commit object ID.
func (*Service) ResolveCommitOID(ctx context.Context, repoRoot, ref string) (string, error) {
	return resolveCommitOID(ctx, repoRoot, ref)
}

// resolveCommitOID verifies that the final object really is a commit.
func resolveCommitOID(ctx context.Context, repoRoot, ref string) (string, error) {
	if ref == "" {
		return "", errors.New("cannot resolve an empty Git ref")
	}
	// rev-parse uses --end-of-options for revisions; -- separates pathspecs instead.
	out, err := gitAt(ctx, localTimeout, repoRoot, revParse, verifyRevision, endRevisionOptions, ref+commitSuffix)
	return stripLineEnding(out), err
}

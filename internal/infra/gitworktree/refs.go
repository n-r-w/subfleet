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
)

// Ref discovery subcommands, formats, and conventional defaults.
const (
	forEachRef       = "for-each-ref"
	refNameFormat    = "--format=%(refname)"
	refDetailsFormat = "--format=%(refname)%00%(objectname)%00%(upstream:short)%00" +
		"%(upstream:track,nobracket)%00%(committerdate:unix)%00%(symref)"
	remoteCommand  = "remote"
	originRemote   = "origin"
	mainBranch     = "main"
	masterBranch   = "master"
	commitSuffix   = "^{commit}"
	verifyRevision = "--verify"
	shortRef       = "--short"
	quietRef       = "--quiet"
)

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

// ListRefs returns branch tips, tracking facts, the default ref, and Git's worktree inventory.
func (s *Service) ListRefs(ctx context.Context, repoRoot string) (RawGitRefs, error) {
	remotes, err := listRemotes(ctx, repoRoot)
	if err != nil {
		return RawGitRefs{}, err
	}
	out, err := gitAt(ctx, localTimeout, repoRoot, forEachRef, refDetailsFormat, localRefPrefix, remoteRefPrefix)
	if err != nil {
		return RawGitRefs{}, err
	}
	refs := RawGitRefs{
		Remotes:       remotes,
		DefaultRemote: mo.EmptyableToOption(preferredRemote(remotes)),
		DefaultBranch: mo.None[string](),
		DefaultRef:    mo.None[string](),
		PickerDefault: mo.None[string](),
		Local:         nil,
		Remote:        nil,
		Worktrees:     nil,
	}
	names, err := refs.readDetails(out)
	if err != nil {
		return RawGitRefs{}, err
	}
	preferred, err := authoritativeDefault(ctx, repoRoot, refs.DefaultRemote.OrEmpty(), names)
	if err != nil {
		return RawGitRefs{}, err
	}
	refs.DefaultRef = mo.EmptyableToOption(preferred)
	refs.DefaultBranch = mo.EmptyableToOption(defaultBranchName(preferred, refs.DefaultRemote.OrEmpty()))
	refs.PickerDefault = refs.DefaultRef
	refs.Worktrees, err = s.ListLinkedWorktrees(ctx, repoRoot)
	if err != nil {
		return RawGitRefs{}, err
	}
	if refs.PickerDefault.IsNone() && refs.DefaultRemote.IsNone() && len(refs.Worktrees) > 0 {
		if branch, ok := refs.Worktrees[0].Branch.Get(); ok {
			if _, exists := names[localRefPrefix+branch]; exists {
				refs.PickerDefault = mo.Some(localRefPrefix + branch)
			}
		}
	}
	return refs, nil
}

// readDetails fills the lists of branch choices and records all known full ref names.
func (r *RawGitRefs) readDetails(out string) (map[string]struct{}, error) {
	names := make(map[string]struct{})
	for line := range strings.SplitSeq(stripLineEnding(out), "\n") {
		if line == "" {
			continue
		}
		fullName, ref, symbolic, err := parseRef(line, r.Remotes)
		if err != nil {
			return nil, err
		}
		names[fullName] = struct{}{}
		if strings.HasPrefix(fullName, localRefPrefix) {
			r.Local = append(r.Local, ref)
		} else if !symbolic || !strings.HasSuffix(fullName, "/"+headName) {
			r.Remote = append(r.Remote, ref)
		}
	}
	return names, nil
}

// parseRef decodes one for-each-ref record and preserves missing tracking counts.
func parseRef(line string, remotes []string) (fullName string, ref workspace.GitRef, symbolic bool, err error) {
	const fieldCount = 6
	fields := strings.Split(line, "\x00")
	if len(fields) != fieldCount {
		return "", workspace.GitRef{}, false, errors.New("malformed Git ref record")
	}
	fullName = fields[0]
	oid, upstream, tracking := fields[1], fields[2], fields[3]
	timestamp, symref := fields[4], fields[5]
	var committedAt time.Time
	if timestamp != "" {
		seconds, parseErr := strconv.ParseInt(timestamp, 10, 64)
		if parseErr != nil {
			return "", workspace.GitRef{}, false, fmt.Errorf("invalid Git committer timestamp: %w", parseErr)
		}
		committedAt = time.Unix(seconds, 0).UTC()
	}
	name, local := strings.CutPrefix(fullName, localRefPrefix)
	var remote string
	if !local {
		name = strings.TrimPrefix(fullName, remoteRefPrefix)
		for _, candidate := range remotes {
			if strings.HasPrefix(name, candidate+"/") && len(candidate) > len(remote) {
				remote = candidate
			}
		}
	}
	ahead, behind, err := parseTracking(tracking, upstream != "")
	if err != nil {
		return "", workspace.GitRef{}, false, err
	}
	return fullName, workspace.GitRef{
		Name:        name,
		OID:         oid,
		Remote:      mo.EmptyableToOption(remote),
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
	_, err := gitAt(ctx, fetchTimeout, repoRoot, fetch, prune, endOptions, remote)
	return err
}

// CheckRefFormat accepts literal short branch names validated by Git.
func (*Service) CheckRefFormat(ctx context.Context, branch string) error {
	const checkFormat, branchOption = "check-ref-format", "--branch"
	if branch == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	// Git 2.53 rejects a -- separator when --branch is used.
	out, err := gitAt(ctx, localTimeout, "", checkFormat, branchOption, branch)
	if err == nil && stripLineEnding(out) != branch {
		return fmt.Errorf("branch name %q is not literal", branch)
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

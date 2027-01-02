package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/samber/mo"
)

// Status and index record markers used by staging, discard and inspection.
const (
	statusCommand   = "status"
	porcelainV2     = "--porcelain=v2"
	noUntracked     = "--untracked-files=no"
	allUntracked    = "--untracked-files=all"
	directorySuffix = "/"
	unmerged        = "u"
	untracked       = "?"
	unchanged       = '.'
	deleted         = 'D'
	modified        = 'M'
	typeChanged     = 'T'
	indexStage      = "--stage"
	listFiles       = "ls-files"
	diffCommand     = "diff"
	cached          = "--cached"
	nameOnly        = "--name-only"
)

// statusEntry is a porcelain v2 observation with independent index and worktree columns.
type statusEntry struct {
	kind      string // Tracked, conflicted or untracked record kind.
	path      string // Checkout-relative path, as emitted by Git.
	x         byte   // Index status relative to HEAD.
	y         byte   // Worktree status relative to the index.
	submodule bool   // Gitlink instead of an ordinary tracked path.
}

// checkoutStatus is a local observation independent of repository ref discovery.
type checkoutStatus struct {
	oid      string            // Full HEAD commit ID, empty before the first commit.
	branch   mo.Option[string] // Attached local branch, if any.
	detached bool              // HEAD holds a commit directly.
	unborn   bool              // HEAD has no initial commit.
	entries  []statusEntry     // Observed status records.
}

// parseStatus consumes NUL-terminated porcelain with rename detection explicitly disabled.
func parseStatus(raw string) (checkoutStatus, error) {
	var state checkoutStatus
	for record := range strings.SplitSeq(strings.TrimSuffix(raw, "\x00"), "\x00") {
		if record == "" {
			continue
		}
		if strings.HasPrefix(record, "# ") {
			state.header(record)
			continue
		}
		entry, err := parseEntry(record)
		if err != nil {
			return checkoutStatus{}, err
		}
		state.entries = append(state.entries, entry)
	}
	return state, nil
}

// header recognizes the HEAD states emitted for a checkout with --branch.
func (s *checkoutStatus) header(record string) {
	const branchOID, branchHead, initial, detached = "# branch.oid ", "# branch.head ", "(initial)", "(detached)"
	if oid, ok := strings.CutPrefix(record, branchOID); ok {
		s.unborn = oid == initial
		if !s.unborn {
			s.oid = oid
		}
	}
	if branch, ok := strings.CutPrefix(record, branchHead); ok {
		s.detached = branch == detached
		s.branch = mo.TupleToOption(branch, !s.detached)
	}
}

// parseEntry preserves literal paths, including spaces, tabs and newlines.
func parseEntry(record string) (statusEntry, error) {
	const ordinary, normalFields, conflictFields = "1", 9, 11
	const submodulePrefix = "S"
	kind, path, _ := strings.Cut(record, " ")
	if kind == untracked {
		// Retain Git's directory marker for mutation selection, validating only the name.
		if err := pathError(strings.TrimSuffix(path, directorySuffix)); err != nil {
			return statusEntry{}, err
		}
		return statusEntry{
			kind:      kind,
			path:      path,
			x:         unchanged,
			y:         unchanged,
			submodule: false,
		}, nil
	}
	var count int
	switch kind {
	case ordinary:
		count = normalFields
	case unmerged:
		count = conflictFields
	default:
		return statusEntry{}, fmt.Errorf("invalid Git status record %q", record)
	}
	fields := strings.SplitN(record, " ", count)
	if len(fields) != count || len(fields[1]) != 2 {
		return statusEntry{}, fmt.Errorf("invalid Git status record %q", record)
	}
	if err := pathError(fields[count-1]); err != nil {
		return statusEntry{}, err
	}
	return statusEntry{
		kind:      kind,
		path:      fields[count-1],
		x:         fields[1][0],
		y:         fields[1][1],
		submodule: strings.HasPrefix(fields[2], submodulePrefix),
	}, nil
}

// indexView preserves the full index for fingerprinting and conflict reporting.
type indexView struct {
	raw       string   // Complete NUL-delimited index records in Git order.
	conflicts []string // Unresolved conflict paths.
}

// readIndex reads every stage, including unresolved conflicts.
func readIndex(ctx context.Context, root string) (indexView, error) {
	raw, err := output(ctx, root, read, listFiles, indexStage, zero, endOptions)
	if err != nil {
		return indexView{}, err
	}
	return parseIndex(raw)
}

// parseIndex validates the index, preserving the original Git representations for hashing.
func parseIndex(raw string) (indexView, error) {
	result := indexView{
		raw:       raw,
		conflicts: nil,
	}
	for row := range strings.SplitSeq(strings.TrimSuffix(raw, "\x00"), "\x00") {
		if row == "" {
			continue
		}
		metadata, path, ok := strings.Cut(row, "\t")
		if !ok {
			return indexView{}, errors.New("malformed Git index record")
		}
		const stageZero = " 0"
		conflict := !strings.HasSuffix(metadata, stageZero)
		if err := pathError(path); err != nil {
			return indexView{}, err
		}
		if conflict {
			result.conflicts = append(result.conflicts, path)
		}
	}
	result.conflicts = slices.Compact(result.conflicts)
	return result, nil
}

// readStatus observes status either for all paths or for literal selections.
func readStatus(
	ctx context.Context, root, untrackedMode string, mode commandMode, paths []string,
) (checkoutStatus, error) {
	const branchOption, noTrackingCounts = "--branch", "--no-ahead-behind"
	args := []string{
		statusCommand, porcelainV2, zero, branchOption, noTrackingCounts, noRenames, untrackedMode, endOptions,
	}
	raw, err := output(ctx, root, mode, append(args, paths...)...)
	if err != nil {
		return checkoutStatus{}, err
	}
	return parseStatus(raw)
}

// readTrackedStatus combines the index and tracked status without scanning untracked files.
func readTrackedStatus(ctx context.Context, root string) (indexView, checkoutStatus, error) {
	index, err := readIndex(ctx, root)
	if err != nil {
		return indexView{}, checkoutStatus{}, err
	}
	state, err := readStatus(ctx, root, noUntracked, read, nil)
	return index, state, err
}

// stagedFlags records only X, supplemented by an index-only observation of intent-to-add paths.
func stagedFlags(
	ctx context.Context, root string, state checkoutStatus,
) (map[string]byte, error) {
	flags := make(map[string]byte)
	for _, entry := range state.entries {
		if entry.x != unchanged {
			flags[entry.path] = entry.x
		}
	}
	// Porcelain normally presents intent-to-add as .A, but reports .D when its file is removed.
	// Ask Git which entries it would show if intent-to-add were visible in the cached diff.
	const showIntent = "--ita-visible-in-index"
	args := []string{diffCommand, cached, showIntent, noRenames, noExternal, noTextconv, nameOnly, zero, endOptions}
	raw, err := output(ctx, root, read, args...)
	if err != nil {
		return nil, err
	}
	for raw != "" {
		var path string
		path, raw, _ = strings.Cut(raw, "\x00")
		if pathErr := pathError(path); pathErr != nil {
			return nil, pathErr
		}
		if _, ok := flags[path]; !ok {
			flags[path] = intentToAdd
		}
	}
	return flags, nil
}

// intentToAdd distinguishes a placeholder from staged additions with the same empty blob.
const intentToAdd = 'I'

// indexHash fingerprints index rows and staged-only flags; no staged changes yield no hash.
func indexHash(ctx context.Context, root string, index indexView, state checkoutStatus) (string, error) {
	flags, err := stagedFlags(ctx, root, state)
	if err != nil || len(flags) == 0 {
		return "", err
	}
	digest := sha256.New()
	_, _ = digest.Write([]byte(index.raw))
	for _, path := range slices.Sorted(maps.Keys(flags)) {
		_, _ = digest.Write([]byte{flags[path]})
		_, _ = digest.Write([]byte(path + "\x00"))
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

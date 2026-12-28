package gitops

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// Draft section options, caps, headers, and truncation markers.
const (
	statOption          = "--stat"
	patchOption         = "--patch"
	draftLogMaxCommits  = "--max-count=50"
	draftMaxLogBytes    = 8 * 1024
	draftMaxStatBytes   = 8 * 1024
	diffFileBoundary    = "\ndiff --git "
	detachedBranchLabel = "(detached)"
	draftBranchPrefix   = "Branch: "
	draftSourcePrefix   = "Source branch: "
	draftTargetPrefix   = "Target branch: "
	draftSectionBreak   = "\n\n"
	draftTruncateFormat = "\n...(diff truncated, %d bytes omitted)\n"
)

// StagedDiffForDraft assembles bounded input from the expected index, never the working tree.
func (s *Service) StagedDiffForDraft(
	ctx context.Context, root, expectedIndexHash string, maxBytes int,
) (text, indexHash string, truncated bool, err error) {
	before, branch, err := s.draftIndexSnapshot(ctx, root)
	if err != nil {
		return "", "", false, err
	}
	if before != expectedIndexHash {
		return "", "", false, gitops.ErrStaleIndex
	}
	if before == "" {
		return "", "", false, gitops.ErrNothingStaged
	}
	header := draftBranchPrefix + branch + draftSectionBreak
	result, cut, err := s.draftComparison(ctx, root, maxBytes, header, comparison{
		revision: "",
		kind:     compareIndex,
	}, "")
	if err != nil {
		return "", "", false, err
	}
	// The stat and patch are separate Git commands. Do not label their output with a stale snapshot.
	after, _, err := s.draftIndexSnapshot(ctx, root)
	if err != nil {
		return "", "", false, err
	}
	if before != after {
		return "", "", false, gitops.ErrStaleIndex
	}
	return result, before, cut, nil
}

// draftIndexSnapshot observes the same staged projection and branch header used by checkout inspection.
func (s *Service) draftIndexSnapshot(ctx context.Context, root string) (hash, branch string, err error) {
	index, state, err := s.readTrackedStatus(ctx, root)
	if err != nil {
		return "", "", err
	}
	hash, err = s.indexHash(ctx, root, index, state)
	if err != nil {
		return "", "", err
	}
	branch = state.branch.OrElse(detachedBranchLabel)
	return hash, branch, nil
}

// ReviewDiffForDraft assembles bounded committed input from the selected target and source.
func (s *Service) ReviewDiffForDraft(
	ctx context.Context, root, sourceRef, targetRef string, maxBytes int,
) (text string, truncated bool, err error) {
	target, source, err := s.resolvePair(ctx, root, targetRef, sourceRef)
	if err != nil {
		return "", false, err
	}
	count, err := s.CommitCountBetween(ctx, root, target, source)
	if err != nil {
		return "", false, err
	}
	if count == 0 {
		return "", false, gitops.ErrReviewNotReady
	}
	header := draftSourcePrefix + formatDraftRef(sourceRef) + "\n" +
		draftTargetPrefix + formatDraftRef(targetRef) + draftSectionBreak
	span := comparison{
		revision: target + threeDots + source,
		kind:     compareTrees,
	}
	return s.draftComparison(ctx, root, maxBytes, header, span, target+twoDots+source)
}

// formatDraftRef trims internal Git ref namespaces so branch context stays readable.
func formatDraftRef(ref string) string {
	if trimmed, ok := strings.CutPrefix(ref, heads); ok {
		return trimmed
	}
	const remotesPrefix = "refs/remotes/"
	if trimmed, ok := strings.CutPrefix(ref, remotesPrefix); ok {
		return trimmed
	}
	return ref
}

// draftComparison extracts bounded log, stat, and patch sections, then assembles them within maxBytes.
func (s *Service) draftComparison(
	ctx context.Context, root string, maxBytes int, header string, c comparison, history string,
) (text string, truncated bool, err error) {
	_, excluded, err := s.changedPaths(ctx, root, c)
	if err != nil {
		return "", false, err
	}
	logText, logCut, err := readDraftLog(ctx, root, history, maxBytes, excluded)
	if err != nil {
		return "", false, err
	}
	statLimit := min(draftMaxStatBytes, max(0, maxBytes))
	statText, statCut, err := readDraftDiff(ctx, root, c.args(statOption), statLimit, excluded)
	if err != nil {
		return "", false, err
	}
	patchText, patchCut, err := readDraftDiff(ctx, root, c.args(patchOption), maxOutput, excluded)
	if err != nil {
		return "", false, err
	}
	text, assembledCut := buildDraftPayload(maxBytes, header, logText, statText, patchText)
	return text, logCut || statCut || patchCut || assembledCut, nil
}

// readDraftLog reads up to 50 one-line commits for a review range within the log byte cap.
func readDraftLog(
	ctx context.Context, root, history string, maxBytes int, excluded []string,
) (text string, truncated bool, err error) {
	if history == "" {
		return "", false, nil
	}
	const oneLine, noDecorate = "--oneline", "--no-decorate"
	buf := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     min(draftMaxLogBytes, max(0, maxBytes)),
		truncated: false,
	}
	args := append([]string{logCommand, oneLine, noDecorate, draftLogMaxCommits, history, endOptions}, excluded...)
	if runErr := run(ctx, root, read, nil, &buf, args...); runErr != nil {
		return "", false, runErr
	}
	return buf.buf.String(), buf.truncated, nil
}

// readDraftDiff executes one diff section (--stat or --patch) with a hard byte ceiling.
func readDraftDiff(
	ctx context.Context, root string, baseArgs []string, limit int, excluded []string,
) (text string, truncated bool, err error) {
	buf := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     limit,
		truncated: false,
	}
	if runErr := run(ctx, root, read, nil, &buf, append(baseArgs, excluded...)...); runErr != nil {
		return "", false, runErr
	}
	return buf.buf.String(), buf.truncated, nil
}

// buildDraftPayload reserves header, log, and stat sections, then shares remaining bytes across file diffs.
func buildDraftPayload(maxBytes int, header, logText, statText, patchText string) (string, bool) {
	// Return empty when path exclusions removed every visible change so empty-draft guards still fire.
	if strings.TrimSpace(logText) == "" && strings.TrimSpace(statText) == "" && strings.TrimSpace(patchText) == "" {
		return "", false
	}
	var out strings.Builder
	truncated := false
	appendSection := func(section string) {
		if section == "" {
			return
		}
		remaining := max(0, maxBytes-out.Len())
		if remaining == 0 {
			truncated = true
			return
		}
		kept := trimValidUTF8(section, remaining)
		if len(kept) < len(section) {
			truncated = true
		}
		out.WriteString(kept)
	}
	appendSection(header)
	appendSection(logText)
	appendSection(statText)
	if patchText != "" {
		remaining := max(0, maxBytes-out.Len())
		formatted, patchCut := formatDraftPatch(patchText, remaining)
		out.WriteString(formatted)
		truncated = truncated || patchCut
	}
	return out.String(), truncated
}

// formatDraftPatch shares a byte budget fairly across per-file unified diff sections.
func formatDraftPatch(patch string, budget int) (string, bool) {
	if budget <= 0 {
		return "", patch != ""
	}
	if len(patch) <= budget && utf8.ValidString(patch) {
		return patch, false
	}
	sections := splitDiffSections(patch)
	if len(sections) == 1 {
		return clipPatchSection(sections[0], budget)
	}
	sizes := make([]int, len(sections))
	for i, section := range sections {
		sizes[i] = len(section)
	}
	alloc := allocateFairBudgets(sizes, budget)
	var out strings.Builder
	out.Grow(min(len(patch), budget))
	truncated := false
	for i, section := range sections {
		kept, cut := clipPatchSection(section, alloc[i])
		out.WriteString(kept)
		truncated = truncated || cut
	}
	return out.String(), truncated
}

// splitDiffSections divides a unified diff at file headers while keeping exact byte boundaries.
func splitDiffSections(diff string) []string {
	var sections []string
	start := 0
	for {
		offset := strings.Index(diff[start:], diffFileBoundary)
		if offset < 0 {
			sections = append(sections, diff[start:])
			return sections
		}
		// Keep the leading newline on the preceding section so concatenation reproduces diff exactly.
		splitAt := start + offset + 1
		sections = append(sections, diff[start:splitAt])
		start = splitAt
	}
}

// allocateFairBudgets water-fills byte allowances so large files cannot starve smaller edits.
func allocateFairBudgets(sizes []int, budget int) []int {
	alloc := make([]int, len(sizes))
	active := make([]int, len(sizes))
	for i := range sizes {
		active[i] = i
	}
	remaining := max(0, budget)
	for len(active) > 0 && remaining > 0 {
		share := remaining / len(active)
		if share == 0 {
			for _, i := range active {
				if remaining == 0 {
					break
				}
				if alloc[i] < sizes[i] {
					alloc[i]++
					remaining--
				}
			}
			break
		}
		next := active[:0]
		for _, i := range active {
			need := sizes[i] - alloc[i]
			grant := min(need, share)
			alloc[i] += grant
			remaining -= grant
			if grant < need {
				next = append(next, i)
			}
		}
		active = next
	}
	return alloc
}

// clipPatchSection bounds one file diff on a UTF-8 and line boundary with an omission marker.
func clipPatchSection(section string, limit int) (string, bool) {
	if len(section) <= limit {
		return strings.ToValidUTF8(section, ""), false
	}
	if limit <= 0 {
		return "", true
	}
	maxMarker := fmt.Sprintf(draftTruncateFormat, len(section))
	if len(maxMarker) >= limit {
		return trimValidUTF8(section, limit), true
	}
	target := limit - len(maxMarker)
	cut := target
	// Prefer a whole-line boundary unless one huge line would discard over half the file's allowance.
	if nl := strings.LastIndexByte(section[:target], '\n'); nl > target/2 {
		cut = nl
	}
	kept := trimValidUTF8(section, cut)
	marker := fmt.Sprintf(draftTruncateFormat, len(section)-len(kept))
	return kept + marker, true
}

// trimValidUTF8 returns a valid UTF-8 prefix of s whose byte length never exceeds maxBytes.
func trimValidUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) > maxBytes {
		end := maxBytes
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end]
	}
	return strings.ToValidUTF8(s, "")
}

package memory

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// Snippet limits bound context and the amount sacrificed to avoid cutting a word.
const (
	snippetContext      = 120
	snippetWordLookback = 24
	snippetEllipsis     = "…"
)

// mayHaveSiblingPassages recognizes continuations and first passages long enough to split.
func mayHaveSiblingPassages(chunk *Chunk) bool {
	return chunk.Index > 0 || utf8.RuneCountInString(chunk.Text) >= passageTarget-passageOverlap
}

// completeWebSnippets checks only displayed hits whose ranked passage could omit a literal.
func (s *Service) completeWebSnippets(
	ctx context.Context,
	query string,
	matches []rankedMatch,
	hits []web.SearchHit,
) error {
	var ids []int64
	for i := range hits {
		chunk := &matches[i].chunk
		if len(hits[i].MatchRanges) != 0 || !mayHaveSiblingPassages(chunk) {
			continue
		}
		ids = append(ids, chunk.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	passages, err := s.store.LoadBlockPassages(ctx, ids)
	if err != nil {
		return err
	}
	for i := range hits {
		block := passages[matches[i].chunk.ID]
		if len(block) <= 1 {
			continue
		}
		if snippet, ranges := literalSnippet(joinPassages(block), query); len(ranges) != 0 {
			hits[i].Snippet, hits[i].MatchRanges, hits[i].SemanticOnly = snippet, ranges, false
		}
	}
	return nil
}

// foldText maps text into its Unicode simple case-folded representation for literal matching.
func foldText(text string) string {
	return strings.Map(foldRune, text)
}

// containsFolded reports whether text contains an already case-folded non-empty substring.
func containsFolded(text, foldedNeedle string) bool {
	return foldedNeedle != "" && strings.Contains(foldText(text), foldedNeedle)
}

// literalSnippet locates literal matches in a bounded context around the first occurrence.
func literalSnippet(text, query string) (string, []web.MatchRange) {
	if query == "" {
		return "", nil
	}
	needle := foldText(query)
	prefix, _, found := strings.Cut(foldText(text), needle)
	if !found {
		return "", nil
	}
	source := []rune(text)
	start, length := utf8.RuneCountInString(prefix), utf8.RuneCountInString(needle)
	from := max(0, start-snippetContext)
	return snippetExcerpt(source, from, min(len(source), start+length+snippetContext), needle, length)
}

// snippetExcerpt marks omitted context and returns UTF-16 ranges for any literal matches.
func snippetExcerpt(source []rune, from, to int, needle string, length int) (string, []web.MatchRange) {
	start, end := from, to
	if from > 0 {
		start = snippetBoundary(source, from, 1)
		for start < to && start-from < snippetWordLookback && unicode.IsSpace(source[start]) {
			start++
		}
	}
	if to < len(source) {
		end = snippetBoundary(source, to, -1)
		for end > start && to-end < snippetWordLookback && unicode.IsSpace(source[end-1]) {
			end--
		}
	}
	excerpt := source[start:end]
	var prefix string
	if from > 0 {
		prefix = snippetEllipsis
	}
	var ranges []web.MatchRange
	if length > 0 {
		// The leading ellipsis contributes one UTF-16 code unit.
		ranges = literalRanges(excerpt, needle, length, utf8.RuneCountInString(prefix))
	}
	if to == len(source) {
		return prefix + string(excerpt), ranges
	}
	return prefix + string(excerpt) + snippetEllipsis, ranges
}

// clipSnippet clips one end at a word boundary and includes the ellipsis in the rune limit.
func clipSnippet(text string, limit int, tail bool) string {
	if limit <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	// When clipping, outer whitespace must not consume the entire visible window.
	if trimmed := strings.TrimSpace(text); trimmed != text {
		text = trimmed
		if utf8.RuneCountInString(text) <= limit {
			return text
		}
	}
	// Keep the first omitted rune so boundary detection can see whether the cut splits a word.
	if tail {
		start := len(text)
		for range limit {
			_, width := utf8.DecodeLastRuneInString(text[:start])
			start -= width
		}
		source := []rune(text[start:])
		cut := snippetEdgeBoundary(source, 1, 1)
		return snippetEllipsis + strings.TrimLeftFunc(string(source[cut:]), unicode.IsSpace)
	}
	source := []rune(clip(text, limit))
	cut := snippetEdgeBoundary(source, limit-1, -1)
	return strings.TrimRightFunc(string(source[:cut]), unicode.IsSpace) + snippetEllipsis
}

// snippetEdgeBoundary keeps the original cut if a word boundary would omit all source text.
func snippetEdgeBoundary(source []rune, cut, inward int) int {
	edge := snippetBoundary(source, cut, inward)
	if edge == 0 || edge == len(source) {
		return cut
	}
	return edge
}

// snippetBoundary moves a cut inward to a nearby word edge or keeps it for an unbroken run.
func snippetBoundary(source []rune, cut, direction int) int {
	for i, pos := 0, cut; i <= snippetWordLookback; i, pos = i+1, pos+direction {
		if pos == 0 || pos == len(source) || !snippetWordRune(source[pos-1]) || !snippetWordRune(source[pos]) {
			return pos
		}
	}
	return cut
}

// snippetWordRune includes common connectors so hyphenated words and contractions stay intact.
func snippetWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) ||
		r == '_' || r == '-' || r == '\'' || r == '’'
}

// literalRanges converts non-overlapping literal occurrences to snippet-relative UTF-16 offsets.
func literalRanges(source []rune, needle string, length, offset int) []web.MatchRange {
	folded := strings.Map(foldRune, string(source))
	var ranges []web.MatchRange
	for {
		before, after, ok := strings.Cut(folded, needle)
		if !ok {
			return ranges
		}
		n := utf8.RuneCountInString(before)
		for _, r := range source[:n] {
			offset += utf16.RuneLen(r)
		}
		start := offset
		for _, r := range source[n : n+length] {
			offset += utf16.RuneLen(r)
		}
		ranges = append(ranges, web.MatchRange{
			Start: start,
			End:   offset,
		})
		source, folded = source[n+length:], after
	}
}

// unmatchedSnippet builds a clean excerpt when a ranked passage has no literal query span.
func unmatchedSnippet(chunk *Chunk, limit int) string {
	if chunk.Index <= 0 {
		source := []rune(clip(chunk.Text, limit+1))
		snippet, _ := snippetExcerpt(source, 0, min(len(source), limit), "", 0)
		return snippet
	}
	source := []rune(clip(chunk.Text, limit+snippetWordLookback*2+1))
	tail := source[continuationStart(source):]
	snippet, _ := snippetExcerpt(tail, 0, min(len(tail), limit), "", 0)
	return snippetEllipsis + snippet
}

// continuationStart advances past a potentially mid-word prefix and leading whitespace on continuation chunks.
func continuationStart(source []rune) int {
	start := 0
	if len(source) > 0 && snippetWordRune(source[0]) {
		pos := 0
		for pos < len(source) && pos < snippetWordLookback && snippetWordRune(source[pos]) {
			pos++
		}
		if pos < len(source) && !snippetWordRune(source[pos]) {
			start = pos
		}
	}
	for start < len(source) && unicode.IsSpace(source[start]) {
		start++
	}
	if start >= len(source) {
		return 0
	}
	return start
}

// foldRune selects a canonical scalar from the Unicode simple case-folding cycle.
func foldRune(r rune) rune {
	if r < utf8.RuneSelf {
		if r >= 'a' && r <= 'z' {
			return r - ('a' - 'A')
		}
		return r
	}
	first := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		first = min(first, next)
	}
	return first
}

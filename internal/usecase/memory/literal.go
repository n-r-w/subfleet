package memory

import (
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

// literalSnippet locates literal matches in a bounded context around the first occurrence.
func literalSnippet(text, query string) (string, []web.MatchRange) {
	if query == "" {
		return "", nil
	}
	needle := strings.Map(foldRune, query)
	prefix, _, found := strings.Cut(strings.Map(foldRune, text), needle)
	if !found {
		return "", nil
	}
	source := []rune(text)
	start, length := utf8.RuneCountInString(prefix), utf8.RuneCountInString(needle)
	from := max(0, start-snippetContext)
	snippet, excerpt := snippetExcerpt(source, from, min(len(source), start+length+snippetContext))
	offset := 0
	if from > 0 {
		offset = 1 // The leading ellipsis contributes one UTF-16 code unit.
	}
	return snippet, literalRanges(excerpt, needle, length, offset)
}

// snippetExcerpt marks omitted context while keeping the unmarked excerpt available for matching.
func snippetExcerpt(source []rune, from, to int) (snippet string, excerpt []rune) {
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
	excerpt = source[start:end]
	snippet = string(excerpt)
	if from > 0 {
		snippet = snippetEllipsis + snippet
	}
	if to < len(source) {
		snippet += snippetEllipsis
	}
	return snippet, excerpt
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
	return identifierRune(r) || r == '-' || r == '\'' || r == '’'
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

// foldRune selects a canonical scalar from the Unicode simple case-folding cycle.
func foldRune(r rune) rune {
	first := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		first = min(first, next)
	}
	return first
}

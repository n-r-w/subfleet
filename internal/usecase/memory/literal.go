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
	if len(excerpt) > 0 && excerpt[len(excerpt)-1] == '.' && !matchEndsExcerpt(excerpt, prefix, ranges) {
		excerpt = excerpt[:len(excerpt)-1]
	}
	return prefix + string(excerpt) + snippetEllipsis, ranges
}

// matchEndsExcerpt reports whether the last character is part of the final highlighted span.
func matchEndsExcerpt(excerpt []rune, prefix string, ranges []web.MatchRange) bool {
	if len(ranges) == 0 {
		return false
	}
	end := utf8.RuneCountInString(prefix)
	for _, r := range excerpt {
		end += utf16.RuneLen(r)
	}
	return ranges[len(ranges)-1].End == end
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

// foldRune selects a canonical scalar from the Unicode simple case-folding cycle.
func foldRune(r rune) rune {
	first := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		first = min(first, next)
	}
	return first
}

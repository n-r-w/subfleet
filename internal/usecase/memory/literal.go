package memory

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// snippetContext is the number of source runes retained on either side of the first match.
const snippetContext = 120

// MatchRange identifies a half-open UTF-16 code-unit range in a returned snippet.
type MatchRange struct {
	Start int // Inclusive start of the match.
	End   int // Exclusive end of the match.
}

// literalSnippet locates literal matches in a bounded context around the first occurrence.
func literalSnippet(text, query string) (string, []MatchRange) {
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
	snippet := source[max(0, start-snippetContext):min(len(source), start+length+snippetContext)]
	return string(snippet), literalRanges(snippet, needle, length)
}

// literalRanges converts non-overlapping literal occurrences to snippet-relative UTF-16 offsets.
func literalRanges(source []rune, needle string, length int) []MatchRange {
	folded := strings.Map(foldRune, string(source))
	var ranges []MatchRange
	var offset int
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
		ranges = append(ranges, MatchRange{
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

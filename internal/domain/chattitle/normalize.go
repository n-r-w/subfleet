package chattitle

import (
	"encoding/json/v2"
	"strings"
	"unicode"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
)

// MaxTitleRunes caps normalized single-line chat titles.
const MaxTitleRunes = 80

// Normalization bounds, punctuation sets, and rejected placeholder echoes.
const (
	minWordBreakRunes    = 40
	maxUnwrapIterations  = 8
	ellipsisSuffix       = "…"
	jsonTitleKey         = "title"
	trailingTitleTrimSet = " \t.:;,"
	truncationTrimSet    = " \t.:;,-–—"
	unicodeLineSep       = "\u2028"
	unicodeParaSep       = "\u2029"
	markdownHeadingChar  = '#'
	boldAsteriskDelim    = "**"
	boldUnderscoreDelim  = "__"
)

// NormalizeTitle cleans raw model output into a single plain-text title of at most MaxTitleRunes.
func NormalizeTitle(raw string) string {
	text := domaintextgen.CleanOutput(raw)
	text = unwrapJSONTitle(text)
	text = firstNonEmptyLine(text)
	text = stripControlChars(text)
	text = stripWrappersAndPrefixes(text)
	text = collapseWhitespace(text)
	text = strings.TrimSpace(strings.TrimRight(text, trailingTitleTrimSet))
	if text == "" || isPlaceholderTitle(text) {
		return ""
	}
	return truncateTitle(text)
}

// unwrapJSONTitle extracts a string "title" property when a model accidentally replies with a JSON object.
func unwrapJSONTitle(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") {
		return text
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return text
	}
	if title, ok := obj[jsonTitleKey].(string); ok {
		return title
	}
	return text
}

// firstNonEmptyLine normalizes line separators and returns the first non-blank line.
func firstNonEmptyLine(text string) string {
	text = normalizeLineEndings(text)
	text = strings.ReplaceAll(text, unicodeLineSep, "\n")
	text = strings.ReplaceAll(text, unicodeParaSep, "\n")
	for line := range strings.SplitSeq(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// stripControlChars turns tabs into spaces and removes other control characters.
func stripControlChars(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// stripWrappersAndPrefixes iteratively removes leading Markdown, labels, outer wrappers, and punctuation.
func stripWrappersAndPrefixes(text string) string {
	for range maxUnwrapIterations {
		next := strings.TrimSpace(text)
		next = stripMarkdownLeader(next)
		next = stripLabelPrefix(next)
		next = unwrapOuterDelimiters(next)
		next = strings.TrimSpace(strings.TrimRight(next, trailingTitleTrimSet))
		if next == text {
			break
		}
		text = next
	}
	return text
}

// stripMarkdownLeader removes a leading Markdown heading or list bullet.
func stripMarkdownLeader(text string) string {
	if strings.HasPrefix(text, "#") {
		rest := strings.TrimLeft(text, string(markdownHeadingChar))
		if trimmed, ok := strings.CutPrefix(rest, " "); ok {
			return strings.TrimSpace(trimmed)
		}
	}
	for _, bullet := range [3]string{"- ", "* ", "• "} {
		if rest, ok := strings.CutPrefix(text, bullet); ok {
			return strings.TrimSpace(rest)
		}
	}
	return text
}

// stripLabelPrefix removes common case-insensitive model label prefixes such as "Title:".
func stripLabelPrefix(text string) string {
	lower := strings.ToLower(text)
	for _, label := range [4]string{"chat title:", "thread title:", "title:", "subject:"} {
		if strings.HasPrefix(lower, label) {
			return strings.TrimSpace(text[len(label):])
		}
	}
	return text
}

// unwrapOuterDelimiters removes matching outer quotes or Markdown emphasis without splitting internal delimiters.
func unwrapOuterDelimiters(text string) string {
	for _, pair := range [7][2]string{
		{boldAsteriskDelim, boldAsteriskDelim},
		{boldUnderscoreDelim, boldUnderscoreDelim},
		{"`", "`"},
		{`"`, `"`},
		{`'`, `'`},
		{"“", "”"},
		{"«", "»"},
	} {
		openDelim, closeDelim := pair[0], pair[1]
		if len(text) <= len(openDelim)+len(closeDelim) {
			continue
		}
		if !strings.HasPrefix(text, openDelim) || !strings.HasSuffix(text, closeDelim) {
			continue
		}
		inner := text[len(openDelim) : len(text)-len(closeDelim)]
		if strings.Contains(inner, closeDelim) {
			continue
		}
		return strings.TrimSpace(inner)
	}
	return text
}

// collapseWhitespace replaces internal whitespace runs with single ASCII spaces.
func collapseWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// isPlaceholderTitle reports whether a normalized title is an unusable generic echo.
func isPlaceholderTitle(text string) bool {
	switch strings.ToLower(text) {
	case "title", "chat title", "new chat", "untitled":
		return true
	default:
		return false
	}
}

// truncateTitle caps text at MaxTitleRunes, preferring a word boundary with an ellipsis when long enough.
func truncateTitle(text string) string {
	runes := []rune(text)
	if len(runes) <= MaxTitleRunes {
		return text
	}
	limit := MaxTitleRunes - 1
	cut := limit
	if !unicode.IsSpace(runes[limit]) {
		for i := limit; i > 0; i-- {
			if unicode.IsSpace(runes[i-1]) {
				if i-1 >= minWordBreakRunes {
					cut = i - 1
				}
				break
			}
		}
	}
	prefix := strings.TrimRight(string(runes[:cut]), truncationTrimSet)
	if prefix == "" {
		prefix = string(runes[:limit])
	}
	return prefix + ellipsisSuffix
}

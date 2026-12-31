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
	maxUnwrapIterations   = 8
	ellipsisSuffix        = "…"
	jsonTitleKey          = "title"
	trailingTitleTrimSet  = " \t.:;,"
	truncationTrimSet     = " \t.:;,-–—"
	unicodeLineSep        = "\u2028"
	unicodeParaSep        = "\u2029"
	markdownHeadingChar   = '#'
	markdownFenceDelim    = "```"
	thinkOpenDelim        = "<think>"
	unicodeThinkOpenDelim = "◁think▷"
	boldAsteriskDelim     = "**"
	boldUnderscoreDelim   = "__"
	italicAsteriskDelim   = "*"
	italicUnderscoreDelim = "_"
	inlineCodeDelim       = "`"
	labelChatTitle        = "chat title"
	labelThreadTitle      = "thread title"
	labelTitle            = "title"
	labelSubject          = "subject"
	placeholderNewChat    = "new chat"
	placeholderUntitled   = "untitled"
)

// titleLabels returns recognized model-generated label prefixes in longest-first order.
func titleLabels() [4]string {
	return [4]string{
		labelChatTitle,
		labelThreadTitle,
		labelTitle,
		labelSubject,
	}
}

// NormalizeTitle cleans raw model output into a single plain-text title of at most MaxTitleRunes.
func NormalizeTitle(raw string) string {
	text := domaintextgen.CleanOutput(raw)
	if text != raw {
		// Repeat output cleanup at most once when the first pass removed an outer wrapper.
		text = domaintextgen.CleanOutput(text)
	}
	if hasLeadingReasoningTag(text) || isEmptyFencedBlock(text) {
		return ""
	}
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

// hasLeadingReasoningTag reports whether an unclosed leading reasoning block survived output cleanup.
func hasLeadingReasoningTag(text string) bool {
	return strings.HasPrefix(text, thinkOpenDelim) || strings.HasPrefix(text, unicodeThinkOpenDelim)
}

// isEmptyFencedBlock reports whether text consists solely of adjacent opening and closing Markdown code fences.
func isEmptyFencedBlock(text string) bool {
	normalized := strings.TrimSpace(normalizeLineEndings(text))
	opening, body, multiline := strings.Cut(normalized, "\n")
	if !multiline || !strings.HasPrefix(strings.TrimSpace(opening), markdownFenceDelim) {
		return false
	}
	return strings.TrimSpace(body) == markdownFenceDelim
}

// unwrapJSONTitle extracts a string "title" property when a model replies with a JSON object,
// treating non-string or empty "title" values as unusable.
func unwrapJSONTitle(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") {
		return text
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return text
	}
	val, hasTitle := obj[jsonTitleKey]
	if !hasTitle {
		return text
	}
	title, ok := val.(string)
	if !ok {
		return ""
	}
	return title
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

// stripLabelPrefix removes common case-insensitive model label prefixes, including Markdown-decorated labels.
func stripLabelPrefix(text string) string {
	if rest, ok := cutPlainLabel(text); ok {
		return rest
	}
	for _, delim := range [5]string{
		boldAsteriskDelim,
		boldUnderscoreDelim,
		italicAsteriskDelim,
		italicUnderscoreDelim,
		inlineCodeDelim,
	} {
		rest, ok := strings.CutPrefix(text, delim)
		if !ok {
			continue
		}
		closeIdx := strings.Index(rest, delim)
		if closeIdx <= 0 {
			return text
		}
		inner := strings.TrimSpace(rest[:closeIdx])
		after := rest[closeIdx+len(delim):]
		if label, hasColon := strings.CutSuffix(inner, ":"); hasColon && isLabelName(label) {
			return strings.TrimSpace(after)
		}
		afterTrimmed := strings.TrimLeft(after, " \t")
		if afterColon, hasColon := strings.CutPrefix(afterTrimmed, ":"); hasColon && isLabelName(inner) {
			return strings.TrimSpace(afterColon)
		}
		return text
	}
	return text
}

// cutPlainLabel strips a bare leading label prefix such as "Title:" or "Chat title:".
func cutPlainLabel(text string) (string, bool) {
	lower := strings.ToLower(text)
	for _, label := range titleLabels() {
		prefix := label + ":"
		if strings.HasPrefix(lower, prefix) {
			return strings.TrimSpace(text[len(prefix):]), true
		}
	}
	return "", false
}

// isLabelName reports whether label matches one of the recognized title-label nouns without a trailing colon.
func isLabelName(label string) bool {
	lower := strings.ToLower(strings.TrimSpace(label))
	for _, candidate := range titleLabels() {
		if lower == candidate {
			return true
		}
	}
	return false
}

// unwrapOuterDelimiters removes matching outer quotes or Markdown emphasis without splitting internal delimiters.
func unwrapOuterDelimiters(text string) string {
	for _, pair := range [9][2]string{
		{boldAsteriskDelim, boldAsteriskDelim},
		{boldUnderscoreDelim, boldUnderscoreDelim},
		{italicAsteriskDelim, italicAsteriskDelim},
		{italicUnderscoreDelim, italicUnderscoreDelim},
		{inlineCodeDelim, inlineCodeDelim},
		{`"`, `"`},
		{`'`, `'`},
		{"“", "”"},
		{"«", "»"},
	} {
		openDelim, closeDelim := pair[0], pair[1]
		if len(text) < len(openDelim)+len(closeDelim) {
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
	case labelTitle, labelChatTitle, placeholderNewChat, placeholderUntitled:
		return true
	default:
		return false
	}
}

// truncateTitle caps text at MaxTitleRunes, backing off to the last available whitespace boundary before hard cutting.
func truncateTitle(text string) string {
	runes := []rune(text)
	if len(runes) <= MaxTitleRunes {
		return text
	}
	limit := MaxTitleRunes - 1
	cut := limit
	if !unicode.IsSpace(runes[limit]) {
		for cut > 0 && !unicode.IsSpace(runes[cut-1]) {
			cut--
		}
	}
	prefix := strings.TrimRight(string(runes[:cut]), truncationTrimSet)
	if prefix == "" {
		prefix = strings.TrimRight(string(runes[:limit]), truncationTrimSet)
		if prefix == "" {
			prefix = string(runes[:limit])
		}
	}
	return prefix + ellipsisSuffix
}

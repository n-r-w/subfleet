package execution

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Inline emphasis uses up to three identical markers. Bound lookahead for unfinished spans.
const (
	maxThinkingNewlines = 2 // Preserve at most one blank line.
	maxThinkingMarker   = 3
	maxThinkingSpan     = 4096
)

// thinkingStream normalizes whitespace and paired emphasis across chunks of one item.
type thinkingStream struct {
	epoch     uint64          // Handle epoch owning the tracked thinking item.
	attempt   int64           // Attempt ID owning the tracked thinking item.
	itemID    string          // Native item ID currently being streamed.
	started   bool            // True after the first non-whitespace byte has been emitted.
	newlines  int             // Pending line breaks buffered before the next non-whitespace byte.
	pendingWS strings.Builder // Pending horizontal spaces/tabs buffered before non-whitespace text.
	cr        bool            // Previous chunk ended in the first half of a possible CRLF.
	pending   string          // Unresolved inline text withheld from display until a delimiter or boundary.
	previous  rune            // Character before pending text, distinguishing word interiors from openers.
}

// matches reports whether an incoming thinking event belongs to the currently tracked item.
func (s *thinkingStream) matches(e DriverEvent) bool {
	return s.started && s.epoch == e.HandleEpoch && s.attempt == e.AttemptID && s.itemID == e.ItemID
}

// reset binds the stream to a new thinking item and clears all buffered text.
func (s *thinkingStream) reset(e DriverEvent) {
	*s = thinkingStream{}
	s.epoch = e.HandleEpoch
	s.attempt = e.AttemptID
	s.itemID = e.ItemID
}

// push emits only text that can no longer be part of an opening delimiter.
func (s *thinkingStream) push(chunk string, final bool) string {
	if s.cr {
		chunk = strings.TrimPrefix(chunk, "\n")
	}
	s.cr = strings.HasSuffix(chunk, "\r")
	var out strings.Builder
	for i := 0; i < len(chunk); {
		switch chunk[i] {
		case '\r':
			if i+1 < len(chunk) && chunk[i+1] == '\n' {
				i++
			}
			i++
			s.noteNewline()
		case '\n':
			i++
			s.noteNewline()
		case ' ', '\t':
			if s.started {
				s.pendingWS.WriteByte(chunk[i])
			}
			i++
		default:
			if s.started {
				for range s.newlines {
					out.WriteByte('\n')
				}
				if s.pendingWS.Len() > 0 {
					out.WriteString(s.pendingWS.String())
				}
			}
			s.started = true
			s.newlines = 0
			s.pendingWS.Reset()
			out.WriteByte(chunk[i])
			i++
		}
	}
	return s.plain(out.String(), final || s.newlines > 0)
}

// noteNewline records a line break after content has started, dropping trailing line spaces.
func (s *thinkingStream) noteNewline() {
	if !s.started {
		return
	}
	s.pendingWS.Reset()
	if s.newlines < maxThinkingNewlines {
		s.newlines++
	}
}

// plain withholds just the undecided suffix between display deadlines. Whitespace
// normalization can already establish a right boundary before emitting the space.
func (s *thinkingStream) plain(chunk string, final bool) string {
	text := s.pending + chunk
	s.pending = ""
	result := text
	if strings.ContainsAny(text, "*_`\\") {
		var consumed int
		result, consumed = stripThinkingEmphasis(text, s.previous, final, s.pendingWS.Len() > 0)
		if consumed < len(text) {
			s.pending = strings.Clone(text[consumed:])
			text = text[:consumed]
		}
	}
	if text != "" {
		s.previous, _ = utf8.DecodeLastRuneInString(text)
	}
	return result
}

// normalizeThinking normalizes a complete non-delta thinking snapshot using the same rules as streaming.
func normalizeThinking(text string) string {
	var s thinkingStream
	return s.push(text, true)
}

// thinkingOpener locates a possible delimiter in the original and compacted text.
type thinkingOpener struct {
	marker string // Exact delimiter run.
	source int    // Start in the current input.
	output int    // Start before removing any nested emphasis.
}

// stripThinkingEmphasis pairs prose markers inside a line without interpreting other Markdown.
// The returned offset is the first byte to reconsider when more input arrives.
func stripThinkingEmphasis(text string, previous rune, final, spaced bool) (plain string, consumed int) {
	out := make([]byte, 0, len(text))
	var open []thinkingOpener
	for i := 0; i < len(text); {
		start := i
		var incomplete bool
		i, incomplete = thinkingToken(text, start, final || spaced)
		marker := text[start:i]
		candidate := thinkingOpener{
			marker: marker,
			source: start,
			output: len(out),
		}
		switch {
		case incomplete:
			open = append(open, candidate)
		case marker == "\n":
			open = open[:0]
		case (marker[0] == '*' || marker[0] == '_') && len(marker) <= maxThinkingMarker:
			before := previous
			if start > 0 {
				before, _ = utf8.DecodeLastRuneInString(text[:start])
			}
			if opensThinkingSpan(before, text[i:]) {
				open = append(open, candidate)
			} else if closesThinkingSpan(before, marker, text[i:], final) {
				if j := matchingThinkingOpener(open, candidate); j >= 0 {
					// Nested pairs may already have shortened the output, not the source.
					pos := open[j].output
					out = append(out[:pos], out[pos+len(marker):]...)
					open = open[:j]
					marker = ""
				}
			}
		}
		out = append(out, marker...)
	}
	// An expired opener is literal, but a younger one can still pair in the next chunk.
	if !final {
		for _, first := range open {
			if len(text)-first.source <= maxThinkingSpan {
				return string(out[:first.output]), first.source
			}
		}
	}
	return string(out), len(text)
}

// opensThinkingSpan excludes identifier interiors, operators and glob prefixes such as *.go and **/.
func opensThinkingSpan(before rune, after string) bool {
	boundary := before == 0 || strings.ContainsRune(" \t\n([{:'\"", before) ||
		(before > unicode.MaxASCII && unicode.IsPunct(before))
	return boundary && after != "" && !strings.ContainsRune(" \t\n./\\", rune(after[0]))
}

// closesThinkingSpan distinguishes sentence punctuation from a filename extension or expression.
func closesThinkingSpan(before rune, marker, after string, final bool) bool {
	if before == 0 || unicode.IsSpace(before) || (before == '/' && marker == "*") {
		return false
	}
	if marker == "__" && literalUnderscoreName(after, final) {
		return false
	}
	if strings.HasPrefix(after, ".") && len(after) > 1 {
		next, _ := utf8.DecodeRuneInString(after[1:])
		if unicode.IsLetter(next) || unicode.IsDigit(next) {
			return false
		}
	}
	next, _ := utf8.DecodeRuneInString(after)
	return after == "" || strings.ContainsRune(" \t\n.,;:!?)]}'\"*_", next) ||
		(next > unicode.MaxASCII && unicode.IsPunct(next))
}

// literalUnderscoreName preserves quoted and compared names. Wait for the next
// non-space character when a deadline falls before a possible comparison.
func literalUnderscoreName(after string, final bool) bool {
	next := strings.TrimLeft(after, " \t")
	return (next == "" && !final) || strings.HasPrefix(next, "=") ||
		strings.HasPrefix(after, "\"") || strings.HasPrefix(after, "'")
}

// matchingThinkingOpener skips unmatched inner markers such as a pointer in bold prose.
func matchingThinkingOpener(open []thinkingOpener, closeMarker thinkingOpener) int {
	for i := len(open) - 1; i >= 0 && closeMarker.source-open[i].source <= maxThinkingSpan; i-- {
		if open[i].marker == closeMarker.marker {
			return i
		}
	}
	return -1
}

// thinkingToken skips escapes and literal code, and reports a token that needs more input.
func thinkingToken(text string, start int, boundary bool) (int, bool) {
	i := start + 1
	switch text[start] {
	case '\\':
		if i < len(text) && text[i] != '\n' {
			return i + 1, false
		}
	case '`':
		for i < len(text) && text[i] == '`' {
			i++
		}
		line, _, newline := strings.Cut(text[i:], "\n")
		if offset := strings.Index(line, text[start:i]); offset >= 0 {
			return i + offset + (i - start), false
		}
		return i + len(line), !newline
	case '*', '_':
		for i < len(text) && text[i] == text[start] {
			i++
		}
	default:
		return i, false
	}
	// A trailing dot may still turn out to introduce an extension, as in *test*.go.
	return i, !boundary && (i == len(text) || text[i:] == ".")
}

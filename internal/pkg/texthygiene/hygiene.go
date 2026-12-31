// Package texthygiene redacts inline binary payloads and internal Subfleet protocol tokens from text.
package texthygiene

import (
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
)

// Redaction placeholders carry no source bytes or protocol coordinates.
const (
	BinaryOmitted            = "[binary omitted]"
	binaryOmittedJSON        = `"[binary omitted]"`
	ProtocolOmitted          = "[protocol field omitted]"
	protocolTokenReplacement = "${1}" + ProtocolOmitted
)

// Structured media JSON keys identify binary payloads returned by tool and attachment schemas.
const (
	mediaTypeKey    = "type"
	mediaDataKey    = "data"
	mediaTypeImage  = "image"
	mediaTypeAudio  = "audio"
	mediaTypeBase64 = "base64"
)

// protocolValue matches a quoted or bare protocol field value.
const protocolValue = `(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;}\]]+)`

// Patterns recognize explicit inline binary payloads and protocol tokens in free-form text.
var (
	dataURI       = regexp.MustCompile(`(?i)data:[a-z0-9/+.-]*(?:;[a-z0-9=._-]+)*;base64,[a-z0-9+/]+={0,2}`)
	tokenField    = regexp.MustCompile(`(?i)"?\borchestrator_token\b"?[\t ]*[:=][\t ]*` + protocolValue)
	protocolToken = regexp.MustCompile(`(^|[^A-Za-z0-9])(sfo_[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?)`)
	longBase64    = regexp.MustCompile(`[A-Za-z0-9+/=]{512,}`)
)

// Sanitize removes structured binary payloads, inline data URIs, and explicit Subfleet protocol tokens.
func Sanitize(text string) string {
	return redactURIsAndTokens(redactStructuredBinary(text))
}

// SanitizeEmbedded runs one embedded structured-media scan followed by URI/token and long-base64 redaction.
func SanitizeEmbedded(text string) string {
	text = redactEmbeddedStructuredBinary(text)
	text = redactURIsAndTokens(text)
	return redactLongBase64(text)
}

// StripPlaceholders removes Subfleet redaction markers produced by this package for usability checks.
func StripPlaceholders(text string) string {
	text = strings.ReplaceAll(text, BinaryOmitted, "")
	return strings.ReplaceAll(text, ProtocolOmitted, "")
}

// redactURIsAndTokens replaces inline base64 data URIs and explicit Subfleet protocol tokens.
func redactURIsAndTokens(text string) string {
	text = dataURI.ReplaceAllString(text, BinaryOmitted)
	text = tokenField.ReplaceAllString(text, ProtocolOmitted)
	return protocolToken.ReplaceAllString(text, protocolTokenReplacement)
}

// redactLongBase64 replaces contiguous raw base64 chunks of at least 512 characters with BinaryOmitted.
func redactLongBase64(text string) string {
	return longBase64.ReplaceAllString(text, BinaryOmitted)
}

// redactEmbeddedStructuredBinary scrubs structured JSON media data fields embedded inside prose or Markdown fences.
func redactEmbeddedStructuredBinary(text string) string {
	if !mayContainStructuredMedia(text) {
		return text
	}
	var spans []byteSpan
	for pos := 0; pos < len(text); {
		rel := strings.IndexByte(text[pos:], '{')
		if rel < 0 {
			break
		}
		start := pos + rel
		sub := text[start:]
		dec := jsontext.NewDecoder(strings.NewReader(sub))
		var local []byteSpan
		if scanJSONValue(dec, sub, &local) {
			for _, span := range local {
				spans = append(spans, byteSpan{
					start: start + span.start,
					end:   start + span.end,
				})
			}
			pos = start + max(int(dec.InputOffset()), 1)
			continue
		}
		pos = start + 1
	}
	if len(spans) == 0 {
		return text
	}
	return applyBinarySpans(text, spans)
}

// RedactBinaryObject replaces a non-empty inline data payload on a recognized media object.
func RedactBinaryObject(obj map[string]any) {
	kind, _ := obj[mediaTypeKey].(string)
	if !isBinaryMediaType(kind) {
		return
	}
	data, ok := obj[mediaDataKey].(string)
	if !ok || data == "" || data == BinaryOmitted {
		return
	}
	obj[mediaDataKey] = BinaryOmitted
}

// mayContainStructuredMedia is a cheap pre-filter before running the JSON token scanner.
func mayContainStructuredMedia(text string) bool {
	if strings.Contains(text, `\u`) && (strings.ContainsRune(text, '{') || strings.ContainsRune(text, '[')) {
		return true
	}
	return strings.Contains(text, `"`+mediaDataKey+`"`) &&
		(strings.Contains(text, `"`+mediaTypeImage+`"`) ||
			strings.Contains(text, `"`+mediaTypeAudio+`"`) ||
			strings.Contains(text, `"`+mediaTypeBase64+`"`))
}

// redactStructuredBinary scrubs structured JSON media data fields in full documents or standalone JSON lines.
func redactStructuredBinary(text string) string {
	if !mayContainStructuredMedia(text) {
		return text
	}
	if redacted, ok := redactJSONBinary(text); ok {
		return redacted
	}
	if !strings.ContainsRune(text, '\n') {
		return text
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		trimmed, hasCR := strings.CutSuffix(line, "\r")
		if redacted, ok := redactJSONBinary(trimmed); ok {
			if hasCR {
				lines[i] = redacted + "\r"
			} else {
				lines[i] = redacted
			}
			changed = true
		}
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "\n")
}

// byteSpan identifies one JSON string token range within a raw JSON input slice.
type byteSpan struct {
	start int // Inclusive opening-quote byte offset.
	end   int // Exclusive byte offset after the closing quote.
}

// redactJSONBinary replaces only matching media data string tokens while preserving all other bytes verbatim.
func redactJSONBinary(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return raw, false
	}
	dec := jsontext.NewDecoder(strings.NewReader(trimmed))
	var spans []byteSpan
	if !scanJSONValue(dec, trimmed, &spans) || len(spans) == 0 {
		return raw, false
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return raw, false
	}
	lead := strings.Index(raw, trimmed)
	shifted := make([]byteSpan, len(spans))
	for i, span := range spans {
		shifted[i] = byteSpan{
			start: lead + span.start,
			end:   lead + span.end,
		}
	}
	return applyBinarySpans(raw, shifted), true
}

// applyBinarySpans replaces each JSON string span in text with binaryOmittedJSON while keeping other bytes verbatim.
func applyBinarySpans(text string, spans []byteSpan) string {
	slices.SortFunc(spans, func(a, b byteSpan) int { return cmp.Compare(a.start, b.start) })
	var out strings.Builder
	out.Grow(len(text))
	cursor := 0
	for _, span := range spans {
		out.WriteString(text[cursor:span.start])
		out.WriteString(binaryOmittedJSON)
		cursor = span.end
	}
	out.WriteString(text[cursor:])
	return out.String()
}

// scanJSONValue validates one JSON value and appends media data string spans.
func scanJSONValue(dec *jsontext.Decoder, src string, spans *[]byteSpan) bool {
	tok, err := dec.ReadToken()
	if err != nil {
		return false
	}
	if tok.Kind() == '{' {
		return scanJSONObject(dec, src, spans)
	}
	if tok.Kind() != '[' {
		return true
	}
	for dec.PeekKind() != ']' {
		if !scanJSONValue(dec, src, spans) {
			return false
		}
	}
	_, err = dec.ReadToken()
	return err == nil
}

// scanJSONObject records media data value spans regardless of key ordering or nested siblings.
func scanJSONObject(dec *jsontext.Decoder, src string, spans *[]byteSpan) bool {
	var isMedia bool
	var dataSpans []byteSpan
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil || keyTok.Kind() != '"' {
			return false
		}
		key := keyTok.String()
		if dec.PeekKind() == '"' && (key == mediaTypeKey || key == mediaDataKey) {
			media, span, ok := scanMediaField(dec, src, key)
			if !ok {
				return false
			}
			isMedia = isMedia || media
			if span.end > span.start {
				dataSpans = append(dataSpans, span)
			}
			continue
		}
		if !scanJSONValue(dec, src, spans) {
			return false
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return false
	}
	if isMedia && len(dataSpans) > 0 {
		*spans = append(*spans, dataSpans...)
	}
	return true
}

// scanMediaField inspects one string-valued type or data field inside a JSON object.
func scanMediaField(dec *jsontext.Decoder, src, key string) (isMedia bool, span byteSpan, ok bool) {
	before := int(dec.InputOffset())
	valTok, err := dec.ReadToken()
	if err != nil {
		return false, byteSpan{}, false
	}
	after := int(dec.InputOffset())
	val := valTok.String()
	if key == mediaTypeKey {
		return isBinaryMediaType(val), byteSpan{}, true
	}
	if val == "" || val == BinaryOmitted {
		return false, byteSpan{}, true
	}
	// InputOffset before ReadToken precedes the colon/whitespace separating key and value.
	quote := strings.IndexByte(src[before:after], '"')
	if quote < 0 {
		return false, byteSpan{}, true
	}
	return false, byteSpan{
		start: before + quote,
		end:   after,
	}, true
}

// isBinaryMediaType reports whether kind is a recognized inline binary media type.
func isBinaryMediaType(kind string) bool {
	return kind == mediaTypeImage || kind == mediaTypeAudio || kind == mediaTypeBase64
}

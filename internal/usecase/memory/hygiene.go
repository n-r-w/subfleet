package memory

import (
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Redaction placeholders carry no source bytes or protocol coordinates.
const (
	binaryOmitted     = "[binary omitted]"
	binaryOmittedJSON = `"[binary omitted]"`
	protocolOmitted   = "[protocol field omitted]"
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

// Patterns recognize explicit inline binary payloads and protocol coordinates in free-form text.
var (
	dataURI            = regexp.MustCompile(`(?i)data:[a-z0-9/+.-]+(?:;[a-z0-9=._-]+)*;base64,[a-z0-9+/]+={0,2}`)
	tokenField         = regexp.MustCompile(`(?i)"?\borchestrator_token\b"?[\t ]*[:=][\t ]*` + protocolValue)
	workflowCoordinate = regexp.MustCompile(`"(?:run_id|revision)"\s*:\s*` + protocolValue)
	protocolToken      = regexp.MustCompile(`\bsfo_[A-Za-z0-9_-]+\b`)
)

// sanitize removes transport payloads and explicit protocol tokens without rewriting other text.
func sanitize(text string) string {
	text = redactStructuredBinary(text)
	text = dataURI.ReplaceAllString(text, binaryOmitted)
	text = tokenField.ReplaceAllString(text, protocolOmitted)
	return protocolToken.ReplaceAllString(text, protocolOmitted)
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
	slices.SortFunc(spans, func(a, b byteSpan) int { return cmp.Compare(a.start, b.start) })
	lead := strings.Index(raw, trimmed)
	var out strings.Builder
	out.Grow(len(raw))
	out.WriteString(raw[:lead])
	cursor := 0
	for _, span := range spans {
		out.WriteString(trimmed[cursor:span.start])
		out.WriteString(binaryOmittedJSON)
		cursor = span.end
	}
	out.WriteString(trimmed[cursor:])
	out.WriteString(raw[lead+len(trimmed):])
	return out.String(), true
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
	if val == "" || val == binaryOmitted {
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

// redactBinaryObject replaces a non-empty inline data payload on a recognized media object.
func redactBinaryObject(obj map[string]any) {
	kind, _ := obj[mediaTypeKey].(string)
	if !isBinaryMediaType(kind) {
		return
	}
	data, ok := obj[mediaDataKey].(string)
	if !ok || data == "" || data == binaryOmitted {
		return
	}
	obj[mediaDataKey] = binaryOmitted
}

// isBinaryMediaType reports whether kind is a recognized inline binary media type.
func isBinaryMediaType(kind string) bool {
	return kind == mediaTypeImage || kind == mediaTypeAudio || kind == mediaTypeBase64
}

// toolContent reads structured Subfleet tools before generic payload display.
func toolContent(
	server, name, subject string,
	args map[string]any,
	output, text string,
	state subfleetmcp.WorkflowCallState,
) (marker, body string) {
	marker = name
	cleanArgs := subfleetmcp.DisplayToolArgs(server, name, args)
	if len(cleanArgs) != 0 {
		sanitizeArguments(cleanArgs)
		formatted := transcript.FormatToolArguments(cleanArgs)
		lines := make([]string, 0, len(formatted)+1)
		lines = append(lines, marker)
		for _, arg := range formatted {
			lines = append(lines, arg.Key+": "+arg.Value)
		}
		marker = joinText(lines...)
	} else {
		marker = joinText(marker, subject)
	}
	payload := cmp.Or(output, text)
	if op := subfleetmcp.WorkflowReadOp(server, name); op != "" {
		parsed := subfleetmcp.ParseWorkflowCall(op, state, args, payload)
		return sanitize(marker), workflowReadText(parsed)
	}
	if call, ok := transcript.ParseSubagentCall(server, name, transcript.SubagentCallState(state), args, payload); ok {
		return sanitize(marker), subagentResult(call)
	}
	return sanitize(
			marker,
		), sanitizeToolBody(
			server,
			name,
			subfleetmcp.DisplayToolResult(server, name, output, text, state),
		)
}

// sanitizeToolBody uses verified workflow identity when a reply omits its workflow ID.
func sanitizeToolBody(server, name, text string) string {
	if subfleetmcp.WorkflowMutationOp(server, name) != "" {
		text = workflowCoordinate.ReplaceAllString(text, protocolOmitted)
	}
	return sanitize(text)
}

// sanitizeArguments cleans a detached display argument tree before any formatting.
func sanitizeArguments(args map[string]any) {
	sanitizeArgument(args)
}

// sanitizeArgument cleans a JSON value, replacing strings and traversing nested containers.
func sanitizeArgument(value any) any {
	switch arg := value.(type) {
	case map[string]any:
		redactBinaryObject(arg)
		for key, child := range arg {
			arg[key] = sanitizeArgument(child)
		}
	case []any:
		for i, child := range arg {
			arg[i] = sanitizeArgument(child)
		}
	case []map[string]any:
		for _, child := range arg {
			sanitizeArgument(child)
		}
	case []string:
		// The display copier only detaches containers that it traverses.
		clean := make([]string, len(arg))
		for i, child := range arg {
			clean[i] = sanitize(child)
		}
		return clean
	case string:
		return sanitize(arg)
	}
	return value
}

// workflowReadText keeps authored workflow details but never serializes run coordinates.
func workflowReadText(call subfleetmcp.WorkflowCall) string {
	const summaryFields = 7
	parts := make([]string, 0, summaryFields+len(call.Runs)+len(call.Workflows))
	parts = append(
		parts,
		call.WorkflowID,
		call.StageID,
		call.StageSummary,
		call.RunStatus,
		call.Reason,
		call.ErrorText,
		call.RawResult,
	)
	for _, run := range call.Runs {
		parts = append(parts, joinText(run.WorkflowID, run.StageID, run.Description))
	}
	for _, definition := range call.Workflows {
		parts = append(parts, joinText(definition.ID, definition.Description))
	}
	return sanitize(joinText(parts...))
}

// subagentResult never serializes the raw init response.
func subagentResult(call transcript.SubagentCall) string {
	if call.Op == transcript.SubagentOpInit {
		return ""
	}
	return sanitize(joinText(call.StartedID, call.StopOutcome, cmp.Or(call.ErrorText, call.RawResult)))
}

// workflowText describes a visible workflow card without opaque run coordinates.
func workflowText(event workflow.Event) string {
	from, to := event.From.OrEmpty(), event.To.OrEmpty()
	return sanitize(joinText(string(event.Kind), event.WorkflowID, from.ID, to.ID, to.Summary,
		event.Ground.OrEmpty(), event.Basis.OrEmpty(), event.Reason.OrEmpty()))
}

// joinText joins available pieces while retaining their verbatim content.
func joinText(parts ...string) string {
	var b strings.Builder
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		if b.Len() != 0 {
			b.WriteByte('\n')
		}
		b.WriteString(part)
	}
	return b.String()
}

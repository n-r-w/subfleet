package memory

import (
	"cmp"
	"encoding/json/v2"
	"regexp"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Redaction placeholders carry no source bytes or protocol coordinates.
const (
	binaryOmitted   = "[binary omitted]"
	protocolOmitted = "[protocol field omitted]"
)

// Structured media JSON keys identify binary payloads returned by tool and attachment schemas.
const (
	mediaTypeKey      = "type"
	mediaDataKey      = "data"
	mediaMimeFieldKey = "media_type"
	mediaTypeImage    = "image"
	mediaTypeAudio    = "audio"
	mediaTypeBase64   = "base64"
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

// redactStructuredBinary scrubs structured JSON media data fields in full documents or standalone JSON lines.
func redactStructuredBinary(text string) string {
	if !strings.Contains(text, `"`+mediaDataKey+`"`) ||
		(!strings.Contains(text, `"`+mediaTypeImage+`"`) &&
			!strings.Contains(text, `"`+mediaTypeAudio+`"`) &&
			!strings.Contains(text, `"`+mediaTypeBase64+`"`)) {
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

// redactJSONBinary decodes one standalone JSON object or array and replaces structured media data fields.
func redactJSONBinary(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return raw, false
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return raw, false
	}
	if !redactBinaryValue(decoded) {
		return raw, false
	}
	encoded, err := json.Marshal(decoded, json.Deterministic(true))
	if err != nil {
		return raw, false
	}
	return string(encoded), true
}

// redactBinaryValue walks a decoded JSON tree and replaces binary media data values in place.
func redactBinaryValue(value any) bool {
	switch node := value.(type) {
	case map[string]any:
		changed := redactBinaryObject(node)
		for _, child := range node {
			if redactBinaryValue(child) {
				changed = true
			}
		}
		return changed
	case []any:
		changed := false
		for _, child := range node {
			if redactBinaryValue(child) {
				changed = true
			}
		}
		return changed
	case []map[string]any:
		changed := false
		for _, child := range node {
			if redactBinaryValue(child) {
				changed = true
			}
		}
		return changed
	default:
		return false
	}
}

// redactBinaryObject replaces a non-empty inline data payload on a recognized media object.
func redactBinaryObject(obj map[string]any) bool {
	if !isBinaryMediaObject(obj) {
		return false
	}
	data, ok := obj[mediaDataKey].(string)
	if !ok || data == "" || data == binaryOmitted {
		return false
	}
	obj[mediaDataKey] = binaryOmitted
	return true
}

// isBinaryMediaObject reports whether obj follows a recognized image, audio, or base64 media envelope.
func isBinaryMediaObject(obj map[string]any) bool {
	kind, _ := obj[mediaTypeKey].(string)
	return kind == mediaTypeImage || kind == mediaTypeAudio ||
		(kind == mediaTypeBase64 && obj[mediaMimeFieldKey] != nil)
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
		if encoded, err := json.Marshal(cleanArgs, json.Deterministic(true)); err == nil {
			marker = joinText(marker, string(encoded))
		}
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

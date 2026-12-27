package memory

import (
	"cmp"
	"encoding/base64"
	"encoding/json/v2"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Redaction placeholders carry no source bytes or protocol coordinates.
const (
	binaryOmitted   = "[binary omitted]"
	protocolOmitted = "[protocol field omitted]"
)

// protocolValue matches a quoted or bare protocol field value.
const protocolValue = `(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;}\]]+)`

// Patterns recognize binary transport encodings and protocol coordinates in free-form text.
var (
	dataURI    = regexp.MustCompile(`(?i)data:[a-z0-9/+.-]+(?:;[a-z0-9=._-]+)*;base64,[a-z0-9+/]+={0,2}`)
	base64Line = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	binaryRun  = regexp.MustCompile(
		`(?:[A-Za-z0-9+/]{24,}={0,2}\r?\n)+[A-Za-z0-9+/]{24,}={0,2}|[A-Za-z0-9+/]{512,}={0,2}`,
	)
	tokenField         = regexp.MustCompile(`(?i)"?\borchestrator_token\b"?[\t ]*[:=][\t ]*` + protocolValue)
	workflowCoordinate = regexp.MustCompile(`"(?:run_id|revision)"\s*:\s*` + protocolValue)
	protocolToken      = regexp.MustCompile(`\bsfo_[A-Za-z0-9_-]+\b`)
)

// sanitize removes transport payloads and private protocol coordinates without rewriting other text.
func sanitize(text string) string {
	text = stripDataURIs(text)
	text = stripBinaryRuns(text)
	text = stripWorkflowJSON(text)
	text = tokenField.ReplaceAllString(text, protocolOmitted)
	return protocolToken.ReplaceAllString(text, protocolOmitted)
}

// stripDataURIs redacts inline payloads without treating the start of the next caption as base64.
func stripDataURIs(text string) string {
	var clean strings.Builder
	var copied int
	for _, span := range dataURI.FindAllStringIndex(text, -1) {
		clean.WriteString(text[copied:span[0]])
		clean.WriteString(binaryOmitted)
		copied = dataURIEnd(text, span[1])
	}
	if copied == 0 {
		return text
	}
	clean.WriteString(text[copied:])
	return clean.String()
}

// dataURIEnd admits complete, plausible wrapped lines only until the payload's first padding.
func dataURIEnd(text string, end int) int {
	for end < len(text) && text[end-1] != '=' {
		tail := strings.TrimPrefix(text[end:], "\r")
		remainder, newline := strings.CutPrefix(tail, "\n")
		if !newline {
			break
		}
		line, _, _ := strings.Cut(remainder, "\n")
		line = strings.TrimSuffix(line, "\r")
		if !base64Line.MatchString(line) || !looksBinary(line) {
			break
		}
		end = len(text) - len(remainder) + len(line)
	}
	return end
}

// stripBinaryRuns redacts complete standalone encodings, not fragments within identifiers.
func stripBinaryRuns(text string) string {
	var clean strings.Builder
	last := 0
	for _, span := range binaryRun.FindAllStringIndex(text, -1) {
		start, end := span[0], span[1]
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if identifierRune(before) || identifierRune(after) {
			continue
		}
		compact := strings.NewReplacer("\n", "", "\r", "").Replace(text[start:end])
		if !looksBinary(compact) {
			continue
		}
		end = wrappedBinaryEnd(text, start, end)
		clean.WriteString(text[last:start])
		clean.WriteString(binaryOmitted)
		last = end
	}
	if last == 0 {
		return text
	}
	clean.WriteString(text[last:])
	return clean.String()
}

// wrappedBinaryEnd includes one short, complete final line after an established wrapped encoding.
func wrappedBinaryEnd(text string, start, end int) int {
	const (
		minimumFullLine = 24
		encodingQuantum = 4
	)
	if text[end-1] == '=' || !strings.ContainsRune(text[start:end], '\n') {
		return end
	}
	rest, ok := strings.CutPrefix(strings.TrimPrefix(text[end:], "\r"), "\n")
	if !ok {
		return end
	}
	line, _, _ := strings.Cut(rest, "\n")
	line = strings.TrimSuffix(line, "\r")
	// Only consume a whole, shorter line of complete base64 quanta, never a prefix of a caption.
	if len(line) >= minimumFullLine || len(line)%encodingQuantum != 0 || !base64Line.MatchString(line) {
		return end
	}
	if _, err := base64.StdEncoding.Strict().DecodeString(line); err != nil {
		return end
	}
	return len(text) - len(rest) + len(line)
}

// identifierRune recognizes neighboring characters that make a candidate part of a word.
func identifierRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// looksBinary rejects invalid encodings and preserves long low-diversity identifiers.
func looksBinary(text string) bool {
	encoding := base64.RawStdEncoding
	padded := strings.HasSuffix(text, "=")
	if padded {
		encoding = base64.StdEncoding
	}
	if _, err := encoding.DecodeString(text); err != nil {
		return false
	}
	var upper, lower, digits, alphabet int
	for _, r := range text {
		switch {
		case unicode.IsUpper(r):
			upper++
		case unicode.IsLower(r):
			lower++
		case unicode.IsDigit(r):
			digits++
		case r == '+' || r == '/':
			alphabet++
		}
	}
	const minimumDistribution = 32
	return padded || alphabet > 0 || min(upper, lower, digits)*minimumDistribution >= len(text)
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

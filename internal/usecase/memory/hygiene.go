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

// Patterns recognize binary transport encodings and protocol coordinates in free-form text.
var (
	dataURI   = regexp.MustCompile(`(?i)data:[a-z0-9/+.-]+(?:;[a-z0-9=._-]+)*;base64,[a-z0-9+/=\r\n]+`)
	binaryRun = regexp.MustCompile(
		`(?:[A-Za-z0-9+/]{24,}={0,2}\r?\n)+[A-Za-z0-9+/]{24,}={0,2}|[A-Za-z0-9+/]{512,}={0,2}`,
	)
	protocolField = regexp.MustCompile(
		`(?i)"?(?:orchestrator_token|run_id|revision)"?[\t ]*[:=][\t ]*` +
			`(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;}\]]+)`,
	)
	protocolToken = regexp.MustCompile(`\bsfo_[A-Za-z0-9_-]+\b`)
)

// sanitize removes transport payloads and private protocol coordinates without rewriting other text.
func sanitize(text string) string {
	text = dataURI.ReplaceAllString(text, binaryOmitted)
	text = stripBinaryRuns(text)
	text = protocolField.ReplaceAllString(text, protocolOmitted)
	return protocolToken.ReplaceAllString(text, protocolOmitted)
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
	return sanitize(marker), sanitize(subfleetmcp.DisplayToolResult(server, name, output, text, state))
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

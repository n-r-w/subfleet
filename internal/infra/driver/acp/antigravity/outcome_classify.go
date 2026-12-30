package antigravity

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// Notice text, poisoned-session markers, and Markdown fence bounds for turn classification.
const (
	retryNoticeText = "⚠ Model produced invalid output."

	verificationRequiredNotice = "⚠ Verification Required"
	validationRequiredMarker   = "VALIDATION_REQUIRED"
	verificationURLPrefix      = "Verification URL: "
	poisonedSessionNotice      = "This session is poisoned and cannot be resumed; start a new session."

	poisonedThinkingSignature = "INVALID_THINKING_SIGNATURE"
	poisonedCorruptedThought  = "corrupted thought signature"
	poisonedFailedRebuild     = "failed to rebuild agent"
	poisonedSessionNotFound   = "session not found"
	poisonedRebuildContext    = "rebuild"
	poisonedCorruptContext    = "corrupt"
	noticeWarningPrefix       = "⚠"
	submatchExpectedLen       = 2
	maxFenceIndent            = 3
	minFenceLen               = 3
)

var (
	// googleRPCFailurePattern matches "⚠ <GOOGLE_RPC_STATUS> (code 4xx/5xx)" failure lines.
	googleRPCFailurePattern = regexp.MustCompile(`^⚠\s+[A-Z][A-Z0-9_]+\s+\(code\s+[45]\d\d\)`)

	// validationURLPatterns extract validation_url from JSON-escaped or double-escaped payloads.
	validationURLJSONPattern        = regexp.MustCompile(`"validation_url"\s*:\s*"((?:\\.|[^"\\])+)"`)
	validationURLDoubleEscPattern   = regexp.MustCompile(`\\"validation_url\\"\s*:\s*\\"((?:\\\\.|[^"\\])+)\\"`)
	validationURLFallbackHTTPRegexp = regexp.MustCompile(`https?://[^\s"'<>\\]+`)
)

// failurePrefixes returns Antigravity's upstream error prefixes emitted inside assistant text.
func failurePrefixes() []string {
	return []string{
		"⚠ Individual quota reached",
		"⚠ Third-party quota reached",
		"⚠ You have exhausted your quota",
		verificationRequiredNotice,
		"⚠ agent executor error:",
		"⚠ failed to construct executor:",
		"⚠ request failed (code",
		"⚠ There was a network issue connecting to the server",
	}
}

// fenceTracker tracks open Markdown fenced code blocks (backtick or tilde) across lines and flushes.
type fenceTracker struct {
	// char is the active fence delimiter ('`' or '~'), or 0 outside a fence.
	char byte
	// length is the delimiter count of the active opening fence.
	length int
}

// step updates fence state for line and reports whether line is part of a fenced code block.
func (f *fenceTracker) step(line string) bool {
	trimmed := trimLeadingIndent(line)
	if f.char != 0 {
		if isClosingFence(trimmed, f.char, f.length) {
			f.char = 0
			f.length = 0
		}
		return true
	}
	if ch, n, ok := parseOpeningFence(trimmed); ok {
		f.char = ch
		f.length = n
		return true
	}
	return false
}

// trimLeadingIndent strips up to three leading spaces per CommonMark fenced code block indentation rules.
func trimLeadingIndent(line string) string {
	spaces := 0
	for spaces < len(line) && spaces < maxFenceIndent && line[spaces] == ' ' {
		spaces++
	}
	return line[spaces:]
}

// parseOpeningFence checks whether trimmed opens a backtick or tilde fenced code block.
func parseOpeningFence(trimmed string) (fenceChar byte, length int, ok bool) {
	if len(trimmed) < minFenceLen || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	ch := trimmed[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < minFenceLen {
		return 0, 0, false
	}
	if ch == '`' && strings.ContainsRune(trimmed[n:], '`') {
		return 0, 0, false
	}
	return ch, n, true
}

// isClosingFence reports whether trimmed closes an active fenced code block of char and length.
func isClosingFence(trimmed string, ch byte, minLen int) bool {
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.TrimSpace(trimmed[n:]) == ""
}

// newBlockFilter constructs a turn-scoped filter that removes unquoted Antigravity retry and failure notices.
func newBlockFilter() updates.BlockFilter {
	var fences fenceTracker
	return func(kind execution.OutputKind, text string) (string, bool) {
		if kind != execution.Text {
			return text, true
		}
		lines := strings.Split(text, "\n")
		kept := make([]string, 0, len(lines))
		for _, line := range lines {
			if fences.step(line) {
				kept = append(kept, line)
				continue
			}
			trimmed := strings.TrimSpace(line)
			if isRetryNotice(trimmed) || isFailureNoticeLine(trimmed) {
				continue
			}
			kept = append(kept, line)
		}
		joined := strings.Join(kept, "\n")
		if strings.TrimSpace(joined) == "" {
			return "", false
		}
		return joined, true
	}
}

// classifiedTurn pairs a classified TurnOutcome with profile-internal transient verification metadata.
type classifiedTurn struct {
	// outcome is the normalized turn result returned to the ACP runtime.
	outcome submission.TurnOutcome
	// transientVerification marks retryable Verification Required failures without a URL.
	transientVerification bool
}

// classifyTurn inspects Antigravity ACP turn signals and optional private log tail to produce a classifiedTurn.
// rawAssistantText holds raw text from the current attempt; attemptText holds filtered text from the current attempt.
func classifyTurn(
	in submission.TurnInput,
	rawAssistantText, attemptText, logPath string,
	logOffset int64,
) classifiedTurn {
	notice := extractFailureNotice(rawAssistantText)
	if in.RPCError != nil {
		return buildFailureOutcome(in.RPCError.Error(), notice, logPath, logOffset)
	}
	if in.StopReason == submission.StopReasonCancelled {
		return classifiedTurn{
			outcome: submission.TurnOutcome{
				Response:     "",
				Failure:      nil,
				Stopped:      true,
				NonResumable: false,
				Diagnostics:  nil,
			},
			transientVerification: false,
		}
	}
	if in.StopReason == submission.StopReasonRefusal {
		primary := notice
		if primary == "" {
			primary = strings.TrimSpace(attemptText)
		}
		if primary == "" {
			primary = "Antigravity ACP peer refused turn"
		}
		return buildFailureOutcome(primary, notice, logPath, logOffset)
	}
	if notice != "" {
		return buildFailureOutcome(notice, notice, logPath, logOffset)
	}
	if strings.TrimSpace(attemptText) == "" && logPath != "" {
		if logTail := common.ReadLogTail(logPath, logOffset, 0); hasExplicitPoisonMarker(logTail) {
			primary := firstPoisonedLogLine(logTail)
			if primary == "" {
				primary = poisonedSessionNotice
			}
			diagnostic := formatFailureDiagnostic(primary, "", logTail, true)
			return classifiedTurn{
				outcome: submission.TurnOutcome{
					Response:     "",
					Failure:      errors.New(diagnostic),
					Stopped:      false,
					NonResumable: true,
					Diagnostics:  []string{diagnostic},
				},
				transientVerification: false,
			}
		}
	}
	return classifiedTurn{
		outcome: submission.TurnOutcome{
			Response:     in.AccumulatedText,
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
			Diagnostics:  nil,
		},
		transientVerification: false,
	}
}

// buildFailureOutcome enriches a detected upstream failure with private log details and poisoned-session detection.
func buildFailureOutcome(primary, notice, logPath string, logOffset int64) classifiedTurn {
	// Normalize only the classification input, not the diagnostic shown to the user.
	normalized := strings.TrimSpace(primary)
	sources := []string{normalized}
	if trimmed := strings.TrimSpace(notice); trimmed != "" && trimmed != normalized {
		sources = append(sources, trimmed)
	}
	needsVerification := isVerificationContext(sources...)
	var validationURL string
	if needsVerification {
		validationURL = extractValidationURL(sources...)
	}
	nonResumable := isPoisoned(sources...)

	validationURL, logTail, nonResumable := enrichFromLogTail(
		sources, logPath, logOffset, validationURL, needsVerification, nonResumable,
	)

	diagnostic := formatFailureDiagnostic(primary, validationURL, logTail, nonResumable)
	return classifiedTurn{
		outcome: submission.TurnOutcome{
			Response:     "",
			Failure:      errors.New(diagnostic),
			Stopped:      false,
			NonResumable: nonResumable,
			Diagnostics:  []string{diagnostic},
		},
		transientVerification: needsVerification && !nonResumable && validationURL == "",
	}
}

// enrichFromLogTail reads the private turn log tail when verification URL or poisoned details may be missing.
func enrichFromLogTail(
	sources []string, logPath string, logOffset int64,
	validationURL string, needsVerification, nonResumable bool,
) (resolvedURL, logTail string, poisoned bool) {
	if logPath == "" || ((!needsVerification || validationURL != "") && nonResumable) {
		return validationURL, "", nonResumable
	}
	logTail = common.ReadLogTail(logPath, logOffset, 0)
	if logTail == "" {
		return validationURL, "", nonResumable
	}
	if needsVerification && validationURL == "" {
		validationURL = extractValidationURLFromLogTail(logTail)
	}
	if !nonResumable {
		nonResumable = isPoisoned(append(sources, logTail)...)
	}
	return validationURL, logTail, nonResumable
}

// formatFailureDiagnostic preserves the original error while appending verification URL or poisoned details.
func formatFailureDiagnostic(primary, validationURL, logTail string, nonResumable bool) string {
	parts := []string{primary}
	if validationURL != "" && !strings.Contains(primary, validationURL) {
		parts = append(parts, verificationURLPrefix+validationURL)
	}
	if nonResumable && !isPoisoned(primary) && logTail != "" {
		if line := firstPoisonedLogLine(logTail); line != "" && !strings.Contains(primary, line) {
			parts = append(parts, line)
		}
	}
	if nonResumable && !strings.Contains(primary, poisonedSessionNotice) {
		parts = append(parts, poisonedSessionNotice)
	}
	return strings.Join(parts, "\n")
}

// isRetryNotice reports whether a trimmed line is Antigravity's benign internal retry notice.
func isRetryNotice(trimmed string) bool {
	return trimmed == retryNoticeText
}

// isFailureNoticeLine reports whether a trimmed line matches an Antigravity upstream failure notice.
func isFailureNoticeLine(trimmed string) bool {
	if trimmed == "" || isRetryNotice(trimmed) {
		return false
	}
	for _, prefix := range failurePrefixes() {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	if googleRPCFailurePattern.MatchString(trimmed) {
		return true
	}
	return strings.HasPrefix(trimmed, noticeWarningPrefix) && isPoisoned(trimmed)
}

// extractFailureNotice returns all unquoted upstream failure notice lines from raw assistant text.
func extractFailureNotice(raw string) string {
	if raw == "" {
		return ""
	}
	var fences fenceTracker
	var matched []string
	for line := range strings.SplitSeq(raw, "\n") {
		if fences.step(line) {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if isFailureNoticeLine(trimmed) {
			matched = append(matched, trimmed)
		}
	}
	return strings.Join(matched, "\n")
}

// isVerificationContext reports whether any failure source mentions account verification.
func isVerificationContext(sources ...string) bool {
	for _, src := range sources {
		if strings.Contains(src, verificationRequiredNotice) ||
			strings.Contains(src, validationRequiredMarker) ||
			strings.Contains(strings.ToLower(src), "verification required") {
			return true
		}
	}
	return false
}

// hasExplicitPoisonMarker reports whether text contains an explicit poisoned-session marker.
func hasExplicitPoisonMarker(text string) bool {
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)
	return strings.Contains(text, poisonedThinkingSignature) ||
		strings.Contains(lower, poisonedCorruptedThought) ||
		strings.Contains(lower, poisonedFailedRebuild)
}

// isPoisoned reports whether the combined failure sources indicate a permanently broken session.
func isPoisoned(sources ...string) bool {
	combined := strings.Join(sources, "\n")
	if combined == "" {
		return false
	}
	if hasExplicitPoisonMarker(combined) {
		return true
	}
	lower := strings.ToLower(combined)
	return strings.Contains(lower, poisonedSessionNotFound) &&
		(strings.Contains(lower, poisonedRebuildContext) || strings.Contains(lower, poisonedCorruptContext))
}

// firstPoisonedLogLine returns the first non-empty line from logTail carrying a poisoned-session marker.
func firstPoisonedLogLine(logTail string) string {
	for line := range strings.SplitSeq(logTail, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && isPoisoned(trimmed) {
			return trimmed
		}
	}
	return ""
}

// extractValidationURL finds a verification URL in already-verified failure notice or error strings.
func extractValidationURL(sources ...string) string {
	for _, src := range sources {
		if url := extractValidationURLFromLine(src); url != "" {
			return url
		}
	}
	return ""
}

// extractValidationURLFromLogTail extracts a validation_url only from log lines containing VALIDATION_REQUIRED.
func extractValidationURLFromLogTail(logTail string) string {
	resolved := ""
	for line := range strings.SplitSeq(logTail, "\n") {
		if !strings.Contains(line, validationRequiredMarker) {
			continue
		}
		if url := extractValidationURLFromLine(line); url != "" {
			resolved = url
		}
	}
	return resolved
}

// extractValidationURLFromLine extracts a JSON-escaped, double-escaped, or fallback HTTP URL from one record.
func extractValidationURLFromLine(src string) string {
	if src == "" {
		return ""
	}
	if match := validationURLJSONPattern.FindStringSubmatch(src); len(match) == submatchExpectedLen {
		if url := unescapeJSONString(match[1]); url != "" {
			return url
		}
	}
	if match := validationURLDoubleEscPattern.FindStringSubmatch(src); len(match) == submatchExpectedLen {
		normalized := strings.ReplaceAll(match[1], `\\`, `\`)
		if url := unescapeJSONString(normalized); url != "" {
			return url
		}
	}
	if strings.Contains(src, validationRequiredMarker) || strings.Contains(src, "validation_url") {
		if url := validationURLFallbackHTTPRegexp.FindString(src); url != "" {
			return strings.TrimRight(url, `.,);]}`)
		}
	}
	return ""
}

// unescapeJSONString decodes JSON escape sequences (such as \u0026 or \/) inside an extracted string literal.
func unescapeJSONString(raw string) string {
	normalized := strings.ReplaceAll(raw, `\/`, `/`)
	unquoted, err := strconv.Unquote(`"` + normalized + `"`)
	if err != nil {
		return strings.TrimSpace(normalized)
	}
	return strings.TrimSpace(unquoted)
}

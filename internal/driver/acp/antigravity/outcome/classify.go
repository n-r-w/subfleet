// Package outcome classifies Antigravity ACP turn completions, hidden upstream failures, and poisoned sessions.
package outcome

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/driver/common"
)

const (
	retryNoticeText = "⚠ Model produced invalid output."

	verificationRequiredNotice = "⚠ Verification Required"
	validationRequiredMarker   = "VALIDATION_REQUIRED"
	verificationURLPrefix      = "Verification URL: "
	poisonedSessionNotice      = "This session is poisoned and cannot be resumed; start a new session."

	poisonedThinkingSignature = "INVALID_THINKING_SIGNATURE"
	poisonedPlaceholderModel  = "MODEL_PLACEHOLDER_"
	poisonedCorruptedThought  = "corrupted thought signature"
	poisonedFailedRebuild     = "failed to rebuild agent"
	poisonedSessionNotFound   = "session not found"
	poisonedRebuildContext    = "rebuild"
	poisonedCorruptContext    = "corrupt"
	noticeWarningPrefix       = "⚠"
	submatchExpectedLen       = 2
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

// FilterBlock removes Antigravity internal retry notices and upstream error notices from normal text progress
// while preserving original leading/trailing whitespace and indentation on retained lines.
func FilterBlock(kind state.OutputKind, text string) (string, bool) {
	if kind != state.Text {
		return text, true
	}
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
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

// Classify inspects Antigravity ACP turn signals and optional private log tail to produce a TurnOutcome.
func Classify(in submission.TurnInput, logPath string, logOffset int64) submission.TurnOutcome {
	if in.RPCError != nil {
		return buildFailureOutcome(in.RPCError.Error(), in.RawAssistantText, logPath, logOffset)
	}
	if in.StopReason == submission.StopReasonCancelled {
		return submission.TurnOutcome{
			Response:     "",
			Failure:      nil,
			Stopped:      true,
			NonResumable: false,
			Diagnostics:  nil,
		}
	}
	notice := extractFailureNotice(in.RawAssistantText)
	if in.StopReason == submission.StopReasonRefusal {
		primary := notice
		if primary == "" {
			primary = strings.TrimSpace(in.RawAssistantText)
		}
		if primary == "" {
			primary = "Antigravity ACP peer refused turn"
		}
		return buildFailureOutcome(primary, in.RawAssistantText, logPath, logOffset)
	}
	if notice != "" {
		return buildFailureOutcome(notice, in.RawAssistantText, logPath, logOffset)
	}
	if strings.TrimSpace(in.RawAssistantText) == "" && strings.TrimSpace(in.AccumulatedText) == "" && logPath != "" {
		if logTail := common.ReadLogTail(logPath, logOffset, 0); isPoisoned(logTail) {
			primary := firstPoisonedLogLine(logTail)
			if primary == "" {
				primary = poisonedSessionNotice
			}
			diagnostic := formatFailureDiagnostic(primary, "", logTail, true)
			return submission.TurnOutcome{
				Response:     "",
				Failure:      errors.New(diagnostic),
				Stopped:      false,
				NonResumable: true,
				Diagnostics:  []string{diagnostic},
			}
		}
	}
	return submission.TurnOutcome{
		Response:     in.AccumulatedText,
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
		Diagnostics:  nil,
	}
}

// buildFailureOutcome enriches a detected upstream failure with private log details and poisoned-session detection.
func buildFailureOutcome(primary, rawAssistant, logPath string, logOffset int64) submission.TurnOutcome {
	primary = strings.TrimSpace(primary)
	sources := []string{primary}
	if trimmed := strings.TrimSpace(rawAssistant); trimmed != "" && trimmed != primary {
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
	return submission.TurnOutcome{
		Response:     "",
		Failure:      errors.New(diagnostic),
		Stopped:      false,
		NonResumable: nonResumable,
		Diagnostics:  []string{diagnostic},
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
		validationURL = extractValidationURL(logTail)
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

// extractFailureNotice returns all matching upstream failure notice lines from raw assistant text.
func extractFailureNotice(raw string) string {
	if raw == "" {
		return ""
	}
	lines := strings.Split(raw, "\n")
	var matched []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if isFailureNoticeLine(trimmed) {
			matched = append(matched, trimmed)
		}
	}
	return strings.Join(matched, "\n")
}

// isVerificationContext reports whether any source mentions account verification.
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

// isPoisoned reports whether the combined failure sources indicate a permanently broken session.
func isPoisoned(sources ...string) bool {
	combined := strings.Join(sources, "\n")
	if combined == "" {
		return false
	}
	lower := strings.ToLower(combined)
	if strings.Contains(combined, poisonedThinkingSignature) ||
		strings.Contains(combined, poisonedPlaceholderModel) ||
		strings.Contains(lower, poisonedCorruptedThought) ||
		strings.Contains(lower, poisonedFailedRebuild) {
		return true
	}
	if strings.Contains(lower, poisonedSessionNotFound) &&
		(strings.Contains(lower, poisonedRebuildContext) || strings.Contains(lower, poisonedCorruptContext)) {
		return true
	}
	return false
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

// extractValidationURL finds a verification URL in JSON-escaped, double-escaped, or VALIDATION_REQUIRED text.
func extractValidationURL(sources ...string) string {
	for _, src := range sources {
		if src == "" {
			continue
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
		for line := range strings.SplitSeq(src, "\n") {
			if !strings.Contains(line, validationRequiredMarker) &&
				!strings.Contains(line, "validation_url") {
				continue
			}
			if url := validationURLFallbackHTTPRegexp.FindString(line); url != "" {
				return strings.TrimRight(url, `.,);]}`)
			}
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

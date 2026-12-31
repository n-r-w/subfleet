package submission

import (
	"errors"
	"regexp"

	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Pi may truncate an HTTP error body inside a quoted header or its array.
const (
	quotedHeaderPattern = `"(?:\\.|[^"\\])*(?:"|$)`
	secretKeyNames      = `(?:authorization|token|secret|password|api[_-]?key)`
)

// Redaction patterns for HTTP error bodies, secret env keys, headers, and inline CLI keys.
var (
	noticeHTTPBody   = regexp.MustCompile(`(?m)(MCP HTTP request failed with status \d+):[^\r\n]*`)
	noticeCredential = regexp.MustCompile(`(?i)\b((?:authorization|(?:x-)?api-key)"?\s*:\s*|bearer[ \t]+)` +
		`(?:\[(?:` + quotedHeaderPattern + `|[^\]"])*(?:\]|$)|` + quotedHeaderPattern +
		`|(?:(?:bearer|basic|token|apikey)[ \t]+)?[^"\s,;}]+)`)
	secretEnvKeyPattern     = regexp.MustCompile(`(?i)` + secretKeyNames)
	credentialAssignPattern = regexp.MustCompile(`(?i)\b(` + secretKeyNames + `"?\s*[:=]\s*)` +
		`(?:"(?:\\.|[^"\\])*"|(?:(?:bearer|basic|token|apikey)[ \t]+)?[^"\s,;}]+)`)
	inlineAPIKeyFlagPattern = regexp.MustCompile(`(?i)(--api-key(?:=|[ \t]+))(?:"(?:\\.|[^"\\])*"|\S+)`)
)

// RedactDiagnostic strips launch proofs, configured secret env values, inline API keys, and credential patterns.
func RedactDiagnostic(text, proof string, env map[string]string, extraArgs []string) string {
	text = common.ReplaceSecrets(text, collectSecrets(proof, env, extraArgs), redactedProof)
	text = noticeHTTPBody.ReplaceAllString(text, "$1")
	text = noticeCredential.ReplaceAllString(text, "${1}"+redactedProof)
	text = credentialAssignPattern.ReplaceAllString(text, "${1}"+redactedProof)
	return inlineAPIKeyFlagPattern.ReplaceAllString(text, "${1}"+redactedProof)
}

// RedactError scrubs sensitive values from err while preserving unchanged errors, context sentinels, and RefusalError.
func RedactError(err error, proof string, env map[string]string, extraArgs []string) error {
	sanitized := common.SanitizeError(err, func(text string) string {
		return RedactDiagnostic(text, proof, env, extraArgs)
	})
	if _, refused := errors.AsType[uc.RefusalError](err); refused {
		if _, preserved := errors.AsType[uc.RefusalError](sanitized); !preserved {
			return uc.RefusalError{Cause: sanitized}
		}
	}
	return sanitized
}

// collectSecrets gathers candidate secret values from the launch proof, env, and inline CLI flags.
func collectSecrets(proof string, env map[string]string, extraArgs []string) []string {
	var secrets []string
	if proof != "" {
		secrets = append(secrets, proof)
	}
	for key, value := range env {
		if value != "" && secretEnvKeyPattern.MatchString(key) {
			secrets = append(secrets, value)
		}
	}
	return append(secrets, launch.InlineAPIKeyValues(extraArgs)...)
}

package session

import "regexp"

// OwnerPrefix identifies orchestrator credentials in diagnostics.
const OwnerPrefix = "sfo_"

// bearerPattern also matches credentials embedded in formatted diagnostics.
var bearerPattern = regexp.MustCompile(OwnerPrefix + "[0-9a-f]{64}")

// MaskBearers removes recognizable Subfleet credentials while preserving the surrounding text.
func MaskBearers(text string) string {
	const hidden = "[redacted]"
	return bearerPattern.ReplaceAllString(text, hidden)
}

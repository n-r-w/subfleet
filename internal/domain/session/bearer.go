package session

import "regexp"

// Bearer prefixes distinguish session proofs from orchestrator credentials.
const (
	SessionPrefix = "sfs_"
	OwnerPrefix   = "sfo_"
)

// bearerPattern also matches credentials embedded in formatted diagnostics.
var bearerPattern = regexp.MustCompile("(?:" + SessionPrefix + "|" + OwnerPrefix + ")[0-9a-f]{64}")

// MaskBearers removes recognizable Subfleet credentials while preserving the surrounding text.
func MaskBearers(text string) string {
	const hidden = "[redacted]"
	return bearerPattern.ReplaceAllString(text, hidden)
}

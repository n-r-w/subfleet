package session

import (
	"regexp"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// bearerPattern also matches credentials embedded in formatted tool results.
var bearerPattern = regexp.MustCompile("(?:" + sessionPrefix + "|" + ownerPrefix + ")[0-9a-f]{64}")

// maskBearer keeps the surrounding tool diagnostic intact.
func maskBearer(text string) string {
	const hidden = "[redacted]"
	return bearerPattern.ReplaceAllString(text, hidden)
}

// protectObservation strips credentials before any output reaches durable history.
func (u *TurnUpdate) protectObservation() {
	p := &u.Progress
	if p.Kind != state.ToolCall && p.Kind != state.ToolResult {
		return
	}
	p.Text = maskBearer(p.Text)
	p.Tool = maskBearer(p.Tool)
	p.ToolID = maskBearer(p.ToolID)
	p.Subject = maskBearer(p.Subject)
	if p.Args != nil {
		p.Args = cleanArguments(p.Args)
	}
}

// cleanArguments removes reserved fields without mutating native delivery state.
func cleanArguments(args map[string]any) map[string]any {
	const ownerKey, sessionKey = "orchestrator_token", "session_token"
	clean := make(map[string]any, len(args))
	for key, value := range args {
		if key != ownerKey && key != sessionKey {
			clean[maskBearer(key)] = cleanValue(value)
		}
	}
	return clean
}

// cleanValue handles nested JSON objects and arrays in observed arguments.
func cleanValue(value any) any {
	switch v := value.(type) {
	case string:
		return maskBearer(v)
	case map[string]any:
		return cleanArguments(v)
	case []any:
		clean := make([]any, len(v))
		for i, x := range v {
			clean[i] = cleanValue(x)
		}
		return clean
	default:
		return v
	}
}

package hook

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
)

const (
	// MaxHookPayload bounds stdin read from client lifecycle hook invocations.
	MaxHookPayload = 4 << 20

	// orchestratorTokenKey is the JSON field carrying a Subfleet bearer token.
	orchestratorTokenKey = "orchestrator_token"

	// maxTokenExtractDepth bounds recursive traversal across nested MCP JSON payloads.
	maxTokenExtractDepth = 6
)

// ExtractOrchestratorToken scans candidate JSON payloads in order and returns the first non-empty orchestrator_token.
// It recursively descends into JSON objects, arrays, and JSON-encoded strings up to a bounded depth.
func ExtractOrchestratorToken(values ...jsontext.Value) string {
	for _, raw := range values {
		if token := extractTokenDepth(raw, maxTokenExtractDepth); token != "" {
			return token
		}
	}
	return ""
}

// extractTokenDepth bounds recursion when inspecting nested MCP tool payloads.
func extractTokenDepth(raw jsontext.Value, depth int) string {
	if depth <= 0 || len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	switch trimmed[0] {
	case '{':
		return extractTokenFromObject(raw, depth)
	case '[':
		return extractTokenFromArray(raw, depth)
	case '"':
		return extractTokenFromString(raw, depth)
	default:
		return ""
	}
}

// extractTokenFromObject inspects a JSON object for orchestrator_token or nested values.
func extractTokenFromObject(raw jsontext.Value, depth int) string {
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if tokRaw, ok := obj[orchestratorTokenKey]; ok {
		var tok string
		if err := json.Unmarshal(tokRaw, &tok); err == nil && strings.TrimSpace(tok) != "" {
			return strings.TrimSpace(tok)
		}
	}
	for _, v := range obj {
		if tok := extractTokenDepth(v, depth-1); tok != "" {
			return tok
		}
	}
	return ""
}

// extractTokenFromArray inspects each element of a JSON array for orchestrator_token.
func extractTokenFromArray(raw jsontext.Value, depth int) string {
	var arr []jsontext.Value
	if err := json.Unmarshal(raw, &arr); err != nil {
		return ""
	}
	for _, elem := range arr {
		if tok := extractTokenDepth(elem, depth-1); tok != "" {
			return tok
		}
	}
	return ""
}

// extractTokenFromString decodes a JSON string containing embedded JSON and searches it for orchestrator_token.
func extractTokenFromString(raw jsontext.Value, depth int) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return extractTokenDepth(jsontext.Value(s), depth-1)
	}
	return ""
}

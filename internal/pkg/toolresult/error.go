// Package toolresult decodes transport-independent tool diagnostics.
package toolresult

import "encoding/json/v2"

// ErrorMessage reads an error string from a decoded tool's JSON result, not a protocol envelope.
func ErrorMessage(payload string, opts ...json.Options) string {
	var result errorResult
	if json.Unmarshal([]byte(payload), &result, opts...) != nil {
		return ""
	}
	return result.Error
}

// errorResult holds the diagnostic field of a tool result.
type errorResult struct {
	// Error is the original tool diagnostic.
	Error string `json:"error"`
}

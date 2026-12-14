package common

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/n-r-w/subfleet/internal/utils/jsonopts"
)

// ToolArguments extracts arguments from an already decoded native field when it contains an object.
func ToolArguments(value jsontext.Value) map[string]any {
	if value.Kind() != jsontext.KindBeginObject {
		return nil
	}
	var object map[string]any
	if err := json.Unmarshal(value, &object, jsonopts.PreserveNumbers()); err != nil {
		return nil
	}
	return object
}

// DefaultToolSubject selects a subject using the argument precedence shared by Pi and Codex.
func DefaultToolSubject(args map[string]any) string {
	return ToolSubject(args, "command", "pattern", "symbol_query", "query", "url", "file_path", "path")
}

// ToolSubject returns the first string argument matching the adapter's ordered subject keys.
func ToolSubject(args map[string]any, keys ...string) string {
	for _, key := range keys {
		if subject, ok := args[key].(string); ok {
			return subject
		}
	}
	return ""
}

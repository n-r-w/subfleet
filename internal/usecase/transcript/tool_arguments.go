package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// emptyToolString makes an explicitly empty argument visible.
const emptyToolString = `""`

// readToolArgs formats the recorded object in stable key order, omitting orchestrator_token to reduce UI noise.
func readToolArgs(args map[string]any) []ToolArgument {
	if len(args) == 0 {
		return nil
	}
	cleaned := subfleetmcp.SanitizeToolArgs(args)
	formatted := make([]ToolArgument, 0, len(cleaned))
	for _, key := range slices.Sorted(maps.Keys(cleaned)) {
		raw := cleaned[key]
		value, stringValue := raw.(string)
		if !stringValue {
			encoded, err := json.Marshal(
				raw,
				json.Deterministic(true),
				jsontext.Multiline(true),
				jsontext.WithIndent("  "),
			)
			if err != nil {
				continue
			}
			value = string(encoded)
		}
		value = normalizeNewlines(value)
		if value == "" {
			value = emptyToolString
		}
		formatted = append(formatted, ToolArgument{
			Key:   collapseWhitespace(key),
			Value: value,
		})
	}
	return formatted
}

// summarizeToolArgs provides a compact preview when the adapter did not identify a subject.
func summarizeToolArgs(args []ToolArgument) string {
	var summary strings.Builder
	for _, arg := range args {
		if summary.Len() != 0 {
			summary.WriteString(", ")
		}
		summary.WriteString(arg.Key)
		summary.WriteString(": ")
		summary.WriteString(collapseWhitespace(arg.Value))
	}
	return summary.String()
}

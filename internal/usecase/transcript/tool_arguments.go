package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
)

const (
	emptyToolString     = `""`                 // emptyToolString makes an explicitly empty argument visible.
	omittedToolArgToken = "orchestrator_token" // omittedToolArgToken omits opaque internal tokens from UI display.
)

// readToolArgs formats the recorded object in stable key order, omitting orchestrator_token to reduce UI noise.
func readToolArgs(args map[string]any) []ToolArgument {
	if len(args) == 0 {
		return nil
	}
	formatted := make([]ToolArgument, 0, len(args))
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if key == omittedToolArgToken {
			continue
		}
		raw := stripOmittedToolArgs(args[key])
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

// stripOmittedToolArgs recursively omits orchestrator_token fields from nested values for clean UI display.
func stripOmittedToolArgs(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cleaned := make(map[string]any, len(typed))
		for k, v := range typed {
			if k == omittedToolArgToken {
				continue
			}
			cleaned[k] = stripOmittedToolArgs(v)
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(typed))
		for i, v := range typed {
			cleaned[i] = stripOmittedToolArgs(v)
		}
		return cleaned
	case []map[string]any:
		cleaned := make([]map[string]any, len(typed))
		for i, item := range typed {
			if item == nil {
				continue
			}
			nested := make(map[string]any, len(item))
			for k, v := range item {
				if k == omittedToolArgToken {
					continue
				}
				nested[k] = stripOmittedToolArgs(v)
			}
			cleaned[i] = nested
		}
		return cleaned
	default:
		return value
	}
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

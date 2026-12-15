package history

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
)

const (
	emptyToolString    = `""`                 // emptyToolString makes an explicitly empty argument visible.
	hiddenToolArgToken = "orchestrator_token" // hiddenToolArgToken omits bearer credentials from rendered args.
)

// ToolArgument holds terminal-safe text for one key and its full value.
type ToolArgument struct {
	Key   string
	Value string
}

// readToolArgs formats the recorded object in stable key order, optionally omitting orchestrator_token.
func readToolArgs(args map[string]any, hideToken bool) []ToolArgument {
	if len(args) == 0 {
		return nil
	}
	formatted := make([]ToolArgument, 0, len(args))
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if hideToken && key == hiddenToolArgToken {
			continue
		}
		raw := args[key]
		if hideToken {
			raw = stripHiddenToolArgs(raw)
		}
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
		value = Clean(value)
		if value == "" {
			value = emptyToolString
		}
		formatted = append(formatted, ToolArgument{
			Key:   SingleLine(key),
			Value: value,
		})
	}
	return formatted
}

// stripHiddenToolArgs removes credential fields from nested argument maps before display.
func stripHiddenToolArgs(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cleaned := make(map[string]any, len(typed))
		for k, v := range typed {
			if k == hiddenToolArgToken {
				continue
			}
			cleaned[k] = stripHiddenToolArgs(v)
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(typed))
		for i, v := range typed {
			cleaned[i] = stripHiddenToolArgs(v)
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
		summary.WriteString(SingleLine(arg.Value))
	}
	return summary.String()
}

package watch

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

// toolArgument holds terminal-safe text for one key and its full value.
type toolArgument struct {
	key   string
	value string
}

// readToolArgs formats the recorded object in stable key order, optionally omitting orchestrator_token.
func readToolArgs(args map[string]any, hideToken bool) []toolArgument {
	if len(args) == 0 {
		return nil
	}
	formatted := make([]toolArgument, 0, len(args))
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
		value = clean(value)
		if value == "" {
			value = emptyToolString
		}
		formatted = append(formatted, toolArgument{
			key:   singleLine(key),
			value: value,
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
func summarizeToolArgs(args []toolArgument) string {
	var summary strings.Builder
	for _, arg := range args {
		if summary.Len() != 0 {
			summary.WriteString(", ")
		}
		summary.WriteString(arg.key)
		summary.WriteString(": ")
		summary.WriteString(singleLine(arg.value))
	}
	return summary.String()
}

// renderToolArgs keeps multiline values indented under their argument names.
func (p *Theme) renderToolArgs(args []toolArgument, width int) []string {
	var rows []string
	for _, arg := range args {
		if strings.Contains(arg.value, "\n") {
			rows = append(rows, p.detailRows(arg.key+":", width, muted)...)
			rows = append(rows, p.detailRows("  "+strings.ReplaceAll(arg.value, "\n", "\n  "), width, textTone)...)
		} else {
			rows = append(rows, p.detailRows(arg.key+": "+arg.value, width, textTone)...)
		}
	}
	return rows
}

package watch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
)

const emptyToolString = `""` // emptyToolString makes an explicitly empty argument visible.

// toolArgument holds terminal-safe text for one key and its full value.
type toolArgument struct {
	key   string
	value string
}

// readToolArgs formats the recorded object in stable key order.
func readToolArgs(args map[string]any) []toolArgument {
	if len(args) == 0 {
		return nil
	}
	formatted := make([]toolArgument, 0, len(args))
	for _, key := range slices.Sorted(maps.Keys(args)) {
		value, stringValue := args[key].(string)
		if !stringValue {
			encoded, err := json.Marshal(
				args[key],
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

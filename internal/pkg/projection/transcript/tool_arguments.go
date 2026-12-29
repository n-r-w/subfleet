package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// emptyToolString makes an explicitly empty argument visible.
const emptyToolString = `""`

// FormatToolArguments formats displayable arguments in stable key order.
func FormatToolArguments(args map[string]any) []ToolArgument {
	if len(args) == 0 {
		return nil
	}
	formatted := make([]ToolArgument, 0, len(args))
	for _, key := range slices.Sorted(maps.Keys(args)) {
		value := FormatToolArgument(args[key])
		if value == "" {
			continue
		}
		formatted = append(formatted, ToolArgument{
			Key:   collapseWhitespace(key),
			Value: value,
		})
	}
	return formatted
}

// FormatToolArgument preserves displayable scalars and structured values for argument projection and path grants.
func FormatToolArgument(raw any) string {
	value, stringValue := raw.(string)
	if !stringValue {
		encoded, err := json.Marshal(raw, json.Deterministic(true), jsontext.Multiline(true), jsontext.WithIndent("  "))
		if err != nil {
			return ""
		}
		value = string(encoded)
	}
	value = normalizeNewlines(value)
	if value == "" {
		return emptyToolString
	}
	return value
}

// BuildToolPreview returns a bounded single-line excerpt using canonical arguments in display order.
func BuildToolPreview(subject string, args []ToolArgument, result string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	preview := collapseWhitespace(subject)
	if preview == "" {
		preview = strings.TrimSpace(summarizeToolArgs(args))
	}
	if preview == "" {
		preview = collapseWhitespace(result)
	}
	if utf8.RuneCountInString(preview) <= maxRunes {
		return preview
	}
	const ellipsis = "…"
	for offset := range preview {
		if maxRunes == 1 {
			return preview[:offset] + ellipsis
		}
		maxRunes--
	}
	return preview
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

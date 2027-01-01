package codenav

import "strings"

// LogicalText maps on-disk text to the editor's LF document without its initial BOM.
func LogicalText(raw string) string {
	text := strings.TrimPrefix(raw, "\uFEFF")
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

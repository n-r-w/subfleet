// Package history projects Operator session history events into terminal-safe semantic transcript entries.
package history

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Clean removes terminal instructions while retaining journal newlines and indentation.
func Clean(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(ansi.Strip(text), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// SingleLine renders arbitrary metadata as one safe summary line.
func SingleLine(s string) string { return strings.Join(strings.Fields(Clean(s)), " ") }

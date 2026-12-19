package logging

import (
	"io"
	"log/slog"
	"regexp"
	"strings"
)

const (
	// errorField is the TextHandler prefix for a quoted error attribute.
	errorField = ` error=`
	// quotedValue matches a complete Go-quoted string in TextHandler output.
	quotedValue = `"(?:[^"\\]|\\.)*"`
)

// foregroundFields also matches ordinary quoted strings so their contents cannot be mistaken for error fields.
var foregroundFields = regexp.MustCompile(errorField + quotedValue + `|` + quotedValue)

// NewForegroundHandler formats daemon diagnostics for humans while keeping control characters escaped.
func NewForegroundHandler(w io.Writer, options *slog.HandlerOptions) *slog.TextHandler {
	return slog.NewTextHandler(foregroundWriter{
		output:    w,
		printable: strings.NewReplacer(`\\`, `\`, `\"`, `"`),
	}, options)
}

// foregroundWriter formats each complete line under the TextHandler's write lock.
type foregroundWriter struct {
	output    io.Writer
	printable *strings.Replacer // printable unescapes quotes and backslashes inside error fields.
}

var _ io.Writer = foregroundWriter{}

// Write makes error fields readable and keeps literal DEL out of the terminal.
func (w foregroundWriter) Write(p []byte) (int, error) {
	line := foregroundFields.ReplaceAllStringFunc(string(p), func(field string) string {
		if strings.HasPrefix(field, errorField) {
			return w.printable.Replace(field)
		}
		return field
	})
	// TextHandler can write DEL literally in an unquoted value.
	line = strings.ReplaceAll(line, "\x7f", `\x7f`)
	if n, err := io.WriteString(w.output, line); err != nil {
		return 0, err
	} else if n != len(line) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

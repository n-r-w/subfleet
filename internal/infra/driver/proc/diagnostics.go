package proc

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/armon/circbuf"
)

// diagnosticLimit bounds the retained bytes of one backend diagnostic stream.
const diagnosticLimit = 64 << 10

// newDiagnosticTail retains recent stderr while accepting all writes until EOF.
func newDiagnosticTail() (*circbuf.Buffer, error) {
	return circbuf.NewBuffer(diagnosticLimit)
}

// stderrText identifies truncation while preserving the original available diagnostic text.
func stderrText(tail *circbuf.Buffer) string {
	data := tail.Bytes()
	if tail.TotalWritten() <= tail.Size() {
		return diagnosticString(data)
	}
	const truncated = "[stderr truncated: showing last %d of %d bytes]\n%s"
	return fmt.Sprintf(truncated, len(data), tail.TotalWritten(), diagnosticString(data))
}

// stdoutPrefix retains only the leading bytes of a command's stdout.
type stdoutPrefix struct {
	// data holds bytes from the start of stdout.
	data []byte
	// written counts all bytes observed, including those discarded past the limit.
	written int
	// limit caps the number of retained bytes.
	limit int
}

// stdoutPrefix drains stdout without retaining bytes beyond the configured limit.
var _ io.Writer = (*stdoutPrefix)(nil)

// Write retains only the prefix but reports a full write so the subprocess pipe keeps draining.
func (p *stdoutPrefix) Write(data []byte) (int, error) {
	p.written += len(data)
	p.data = append(p.data, data[:min(len(data), p.limit-len(p.data))]...)
	return len(data), nil
}

// versionText gives the parser only complete lines when stdout was truncated.
func (p *stdoutPrefix) versionText() string {
	if p.written == len(p.data) {
		return string(p.data)
	}
	end := bytes.LastIndexByte(p.data, '\n')
	return string(p.data[:end+1])
}

// diagnosticText distinguishes clipped probe stdout from the complete transcript.
func (p *stdoutPrefix) diagnosticText() string {
	text := diagnosticString(p.data)
	if p.written == len(p.data) {
		return text
	}
	const truncated = "%s\n[stdout truncated: showing first %d of %d bytes]\n"
	return fmt.Sprintf(truncated, text, len(p.data), p.written)
}

// diagnosticString escapes invalid bytes, including incomplete runes at a clipping boundary.
func diagnosticString(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	var out strings.Builder
	out.Grow(len(data))
	for len(data) > 0 {
		r, width := utf8.DecodeRune(data)
		if r == utf8.RuneError && width == 1 {
			quoted := strconv.Quote(string(data[:1]))
			out.WriteString(quoted[1 : len(quoted)-1])
		} else {
			out.Write(data[:width])
		}
		data = data[width:]
	}
	return out.String()
}

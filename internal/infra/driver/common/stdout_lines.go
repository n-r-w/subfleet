package common

import (
	"bufio"
	"bytes"
	"io"
	"iter"
)

// StdoutLines yields LF-delimited records without a size limit, then any terminal read failure.
func StdoutLines(r io.Reader) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		reader := bufio.NewReader(r)
		for {
			line, err := reader.ReadBytes('\n')
			// A terminal read can still carry a final unterminated record.
			if len(line) != 0 {
				line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'})
				if !yield(line, nil) {
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					yield(nil, err)
				}
				return
			}
		}
	}
}

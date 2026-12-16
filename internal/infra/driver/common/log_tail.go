package common

import (
	"errors"
	"io"
	"os"
)

// defaultMaxLogTailBytes bounds a turn-scoped private diagnostic log read when no custom limit is passed.
const defaultMaxLogTailBytes int64 = 256 << 10

// LogOffset returns the current byte size of path, or zero when path is empty or does not exist.
func LogOffset(path string) int64 {
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// ReadLogTail performs one bounded read of bytes written to path after offset.
func ReadLogTail(path string, offset, maxBytes int64) string {
	if path == "" {
		return ""
	}
	if offset < 0 {
		offset = 0
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxLogTailBytes
	}
	//nolint:gosec // Path is a daemon-owned private diagnostic log file.
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	if size <= offset {
		return ""
	}
	start := offset
	if size-start > maxBytes {
		start = size - maxBytes
	}
	buf := make([]byte, size-start)
	n, err := file.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	return string(buf[:n])
}

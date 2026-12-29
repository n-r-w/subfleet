package liveworkspace

import (
	"errors"
	"io/fs"
	"syscall"
)

// fallbackCause is used when a diagnostic cannot be projected without copying arbitrary text.
const fallbackCause = "workspace observation failed; see daemon diagnostics"

// monitorCause projects a path-free category without copying wrapper text or opaque Git output.
func monitorCause(err error) string {
	if err == nil {
		return ""
	}
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return errno.Error()
	}
	for _, cause := range []error{fs.ErrNotExist, fs.ErrPermission, fs.ErrInvalid, fs.ErrClosed} {
		if errors.Is(err, cause) {
			return cause.Error()
		}
	}
	return fallbackCause
}

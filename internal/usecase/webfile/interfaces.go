// Package webfile authorizes and inspects host files referenced by served transcripts.
package webfile

import (
	"context"
	"errors"
	"io"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=webfile -build_constraint=!integration

// Host access errors retain the underlying OS cause when available.
var (
	ErrDenied     = errors.New("protected path")
	ErrNotFound   = errors.New("missing host file")
	ErrPermission = errors.New("host permission denied")
	ErrNonRegular = errors.New("non-regular host file")
)

// HostFileReader checks policy without I/O during projection and again when opening.
type HostFileReader interface {
	IsRegular(path string) bool
	IsDenied(path string) bool
	Open(ctx context.Context, path string) (HostFile, error)
}

// HostFile contains a verified regular file and its resolved host path.
type HostFile struct {
	Path    string            // Resolved canonical filesystem path of the opened file.
	Size    int64             // Reported file size in bytes at open time.
	Content io.ReadSeekCloser // Open seekable reader positioned at offset zero.
}

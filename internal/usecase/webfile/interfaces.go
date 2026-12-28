// Package webfile authorizes and inspects host files selected in the browser or referenced in transcripts.
package webfile

import (
	"context"
	"errors"
	"io"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=webfile -build_constraint=!integration

// Host access errors retain the underlying OS cause when available.
var (
	ErrDenied     = errors.New("protected path")
	ErrNotFound   = errors.New("missing host file")
	ErrPermission = errors.New("host permission denied")
	ErrNonRegular = errors.New("non-regular host file")
)

// BrowserOpenOwner identifies a validated owner and optional checkout for file admission.
type BrowserOpenOwner struct {
	OriginKind web.FileOriginKind // Whether the grant is attributed to a task or project.
	OwnerID    string             // Task identifier or registered project key.
	WorktreeID mo.Option[string]  // Linked checkout selector for project-relative opens.
}

// BrowserPathResolver admits requested paths before any browser grant is issued.
type BrowserPathResolver interface {
	// ResolveProjectFile verifies a checkout and admits a path within it.
	ResolveProjectFile(ctx context.Context, owner BrowserOpenOwner, relPath string) (string, error)
	// ResolveHostFile verifies the owner and admits a host path.
	ResolveHostFile(ctx context.Context, owner BrowserOpenOwner, hostPath string) (string, error)
}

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

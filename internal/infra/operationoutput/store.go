// Package operationoutput stores the private, short-lived output of workspace operations.
package operationoutput

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Storage modes, naming and preview size apply equally to setup and fetch output.
const (
	directoryMode = 0o700
	fileMode      = 0o600
	logSuffix     = ".log"
	previewLimit  = 4096
)

// Store holds the private output directory used by the daemon.
type Store struct {
	// dir is the startup-bound path to the temporary output directory.
	dir string
}

// Store implements the workspace output lifecycle.
var _ wsuc.OperationOutputs = (*Store)(nil)

// New binds the output store to a directory without touching the filesystem.
func New(dir string) *Store { return &Store{dir: dir} }

// Create opens a new file exclusively for a validated operation identity.
func (s *Store) Create(id string) (wsuc.OperationOutputWriter, error) {
	if err := os.MkdirAll(s.dir, directoryMode); err != nil {
		return nil, fmt.Errorf("create operation output directory: %w", err)
	}
	f, err := os.OpenFile(s.path(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return nil, fmt.Errorf("create operation output: %w", err)
	}
	return &writer{
		file:    f,
		bytes:   0,
		preview: nil,
	}, nil
}

// Open streams the file for a validated operation identity.
func (s *Store) Open(id string) (io.ReadCloser, error) { return os.Open(s.path(id)) }

// Remove unlinks the identified file, if it exists.
func (s *Store) Remove(id string) error {
	err := os.Remove(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Sweep removes only operation output entries left by the previous daemon.
func (s *Store) Sweep() error {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failures error
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(
			entry.Name(),
			logSuffix,
		); ok && workspace.ValidOperationID(id) &&
			!entry.IsDir() {
			failures = errors.Join(failures, s.Remove(id))
		}
	}
	return failures
}

// path maps the validated operation identity to its temporary output filename.
func (s *Store) path(id string) string { return filepath.Join(s.dir, id+logSuffix) }

// writer records all written bytes while keeping only the preview prefix in memory.
type writer struct {
	// file holds the full byte stream.
	file *os.File
	// bytes counts bytes successfully written to the file.
	bytes int64
	// preview retains the initial bytes for the poll response.
	preview []byte
}

// writer implements workspace's stream and summary contract.
var _ wsuc.OperationOutputWriter = (*writer)(nil)

// Write appends output and tracks only bytes accepted by the file.
func (w *writer) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	w.bytes += int64(n)
	w.preview = append(w.preview, p[:min(n, previewLimit-len(w.preview))]...)
	return n, err
}

// Close closes the output file and reports any underlying error.
func (w *writer) Close() error { return w.file.Close() }

// Summary reports the current count and preview without rereading the file.
func (w *writer) Summary() wsuc.OperationOutput {
	return wsuc.OperationOutput{
		OutputBytes:   w.bytes,
		OutputPreview: string(w.preview),
	}
}

package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// ProvisionOperation is a compact status snapshot; full output is read separately.
type ProvisionOperation struct {
	// ID is the original client operation key.
	ID string
	// Phase describes current progress or the terminal outcome.
	Phase workspace.ProvisionPhase
	// Worktree is set on successful provision.
	Worktree mo.Option[workspace.Worktree]
	// Err preserves the original provisioning and rollback failures.
	Err error
	// OutputBytes counts complete output written to a retained file.
	OutputBytes int64
	// OutputPreview is a short prefix of retained output.
	OutputPreview string
}

// provision tracks one admission and background operation under the Service's mutex.
type provision struct {
	// request is the exact client payload that claimed the operation ID.
	request ProvisionRequest
	// value is the current pollable state.
	value ProvisionOperation
	// cancel interrupts initial admission or a running worker.
	cancel context.CancelFunc
	// admitted is closed after initial admission settles.
	admitted chan struct{}
	// admitErr is an initial validation or registry write error.
	admitErr error
	// ended is the terminal timestamp used for TTL expiry.
	ended time.Time
}

// setPhase atomically publishes a worker's current step.
func (s *Service) setPhase(op *provision, phase workspace.ProvisionPhase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op.value.Phase = phase
}

// operationPath is derived only after operation ID validation.
func (s *Service) operationPath(id string) string {
	return filepath.Join(s.options.TempOpsDir, id+operationLogSuffix)
}

// saveOperationOutput records complete non-script output with a separately bounded preview.
func (s *Service) saveOperationOutput(id, data string) (SetupScriptResult, error) {
	if err := os.MkdirAll(s.options.TempOpsDir, operationDirectoryMode); err != nil {
		return SetupScriptResult{}, err
	}
	f, err := os.OpenFile(s.operationPath(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, operationOutputMode)
	if err != nil {
		return SetupScriptResult{}, err
	}
	n, err := f.WriteString(data)
	return SetupScriptResult{
		OutputBytes:   int64(n),
		OutputPreview: data[:min(n, outputPreviewBytes)],
	}, errors.Join(err, f.Close())
}

// completeOperation retains terminal state until the configured expiry.
func (s *Service) completeOperation(
	op *provision,
	phase workspace.ProvisionPhase,
	w mo.Option[workspace.Worktree],
	output SetupScriptResult,
	err error,
) {
	s.mu.Lock()
	op.value.Phase, op.value.Worktree, op.value.Err = phase, w, err
	op.value.OutputBytes = output.OutputBytes
	// The JSON preview can end in a partial rune; the downloadable file stays byte-for-byte unchanged.
	op.value.OutputPreview = strings.ToValidUTF8(output.OutputPreview, string(utf8.RuneError))
	op.ended = s.options.Now()
	op.cancel = nil
	s.mu.Unlock()
	time.AfterFunc(s.options.OperationTTL, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.operations[op.request.OperationID] == op && s.expired(op) {
			s.evictLocked(op)
		}
	})
}

// expired reports whether an operation's terminal state passed its retention boundary.
func (s *Service) expired(op *provision) bool {
	return !op.ended.IsZero() && !s.options.Now().Before(op.ended.Add(s.options.OperationTTL))
}

// evictLocked retires a terminal snapshot and its associated output together.
func (s *Service) evictLocked(op *provision) {
	delete(s.operations, op.request.OperationID)
	path := s.operationPath(op.request.OperationID)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.WarnContext(context.Background(), "remove expired worktree operation output", "path", path, "error", err)
	}
}

// GetOperation retrieves a retained operation state without reading its output file.
func (s *Service) GetOperation(id string) (ProvisionOperation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := s.lookupLocked(id)
	if err != nil {
		return ProvisionOperation{}, err
	}
	return op.value, nil
}

// OpenOperationOutput opens the complete retained output without reading it into memory.
func (s *Service) OpenOperationOutput(id string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := s.lookupLocked(id)
	if err != nil {
		return nil, err
	}
	if op.value.OutputBytes == 0 {
		return nil, workspace.ErrOperationNotFound
	}
	file, err := os.Open(s.operationPath(id))
	if err != nil {
		return nil, fmt.Errorf("open operation output: %w", err)
	}
	return file, nil
}

// CancelOperation requests cancellation; the worker owns cleanup and terminal state.
func (s *Service) CancelOperation(id string) (ProvisionOperation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := s.lookupLocked(id)
	if err != nil {
		return ProvisionOperation{}, err
	}
	if op.cancel != nil {
		op.cancel()
	}
	return op.value, nil
}

// lookupLocked expires operations before exposing state or output.
func (s *Service) lookupLocked(id string) (*provision, error) {
	op := s.operations[id]
	if op == nil {
		return nil, workspace.ErrOperationNotFound
	}
	if s.expired(op) {
		s.evictLocked(op)
		return nil, workspace.ErrOperationNotFound
	}
	return op, nil
}

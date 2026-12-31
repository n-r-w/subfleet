package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// ProvisionOperation is the Workbench contract for this workspace operation.
type ProvisionOperation = web.ProvisionOperation

// operationRequest identifies the exact submission for idempotent admission across both routes.
type operationRequest struct {
	// worktree is populated only by the worktree endpoint.
	worktree ProvisionRequest
	// project is populated only by the project endpoint.
	project web.CreateProjectRequest
}

// equal compares idempotent operation submissions by value, including normalized project group IDs.
func (a operationRequest) equal(b operationRequest) bool {
	return a.worktree == b.worktree &&
		a.project.DisplayName == b.project.DisplayName &&
		a.project.OperationID == b.project.OperationID &&
		a.project.ParentPath == b.project.ParentPath &&
		a.project.FolderName == b.project.FolderName &&
		a.project.InitializeGit == b.project.InitializeGit &&
		a.project.RepositoryURL == b.project.RepositoryURL &&
		slices.Equal(a.project.GroupIDs, b.project.GroupIDs)
}

// provision tracks one admission and background operation under the Service's mutex.
type provision struct {
	// request is the exact client payload that claimed the operation ID.
	request operationRequest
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
	// eviction is closed after the previous file is removed and the ID may be reused.
	eviction chan struct{}
}

// setPhase atomically publishes a worker's current step.
func (s *Service) setPhase(op *provision, phase workspace.ProvisionPhase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op.value.Phase = phase
}

// captureOperationOutput shares storage and output summaries between setup and fetch failures.
func (s *Service) captureOperationOutput(id string, write func(io.Writer) error) (OperationOutput, error) {
	output, err := s.outputs.Create(id)
	if err != nil {
		return OperationOutput{}, err
	}
	err = write(output)
	return output.Summary(), errors.Join(err, output.Close())
}

// completeOperation retains terminal state until the configured expiry.
func (s *Service) completeOperation(
	op *provision,
	phase workspace.ProvisionPhase,
	w mo.Option[workspace.Worktree],
	p mo.Option[ProjectSummary],
	output OperationOutput,
	err error,
) {
	s.mu.Lock()
	op.value.Phase, op.value.Worktree, op.value.Project, op.value.Err = phase, w, p, err
	op.value.OutputBytes = output.OutputBytes
	// The JSON preview can end in a partial rune; the downloadable file stays byte-for-byte unchanged.
	op.value.OutputPreview = strings.ToValidUTF8(output.OutputPreview, string(utf8.RuneError))
	op.ended = s.options.Now()
	op.cancel = nil
	s.mu.Unlock()
	time.AfterFunc(s.options.OperationTTL, func() { s.evictExpired(op) })
}

// evictExpired claims timer-driven eviction only if this generation is still current.
func (s *Service) evictExpired(op *provision) {
	s.mu.Lock()
	owner := false
	if s.operations[op.value.ID] == op && s.expired(op) {
		_, owner = s.claimEvictionLocked(op)
	}
	s.mu.Unlock()
	if owner {
		s.evictOperation(op)
	}
}

// expired reports whether an operation's terminal state passed its retention boundary.
func (s *Service) expired(op *provision) bool {
	return !op.ended.IsZero() && !s.options.Now().Before(op.ended.Add(s.options.OperationTTL))
}

// claimEvictionLocked keeps the expired ID reserved while one caller removes its file.
func (*Service) claimEvictionLocked(op *provision) (done <-chan struct{}, owner bool) {
	if op.eviction != nil {
		return op.eviction, false
	}
	op.eviction = make(chan struct{})
	return op.eviction, true
}

// evictOperation removes the expired file before releasing the ID for reuse.
func (s *Service) evictOperation(op *provision) {
	id := op.value.ID
	if err := s.outputs.Remove(id); err != nil {
		slog.WarnContext(
			context.Background(),
			"remove expired worktree operation output",
			"operation_id",
			id,
			"error",
			err,
		)
	}
	s.mu.Lock()
	delete(s.operations, id)
	close(op.eviction)
	s.mu.Unlock()
}

// GetOperation retrieves a retained operation state without reading its output file.
func (s *Service) GetOperation(ctx context.Context, id string) (ProvisionOperation, error) {
	if err := ctx.Err(); err != nil {
		return ProvisionOperation{}, err
	}
	_, value, err := s.operationState(id, false)
	return value, err
}

// OpenOperationOutput opens the complete retained output without reading it into memory.
func (s *Service) OpenOperationOutput(id string) (io.ReadCloser, error) {
	op, snapshot, err := s.operationState(id, false)
	if err != nil {
		return nil, err
	}
	if snapshot.OutputBytes == 0 {
		return nil, workspace.ErrOperationNotFound
	}
	file, err := s.outputs.Open(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, workspace.ErrOperationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open operation output: %w", err)
	}
	// The same client ID can be reused after expiry. Never serve a replacement log to this request.
	s.mu.Lock()
	current := s.operations[id] == op && !s.expired(op)
	s.mu.Unlock()
	if !current {
		return nil, errors.Join(workspace.ErrOperationNotFound, file.Close())
	}
	return file, nil
}

// CancelOperation requests cancellation; the worker owns cleanup and terminal state.
func (s *Service) CancelOperation(ctx context.Context, id string) (ProvisionOperation, error) {
	if err := ctx.Err(); err != nil {
		return ProvisionOperation{}, err
	}
	_, value, err := s.operationState(id, true)
	return value, err
}

// operationState reads or cancels an unexpired operation, retiring expired output after unlocking.
func (s *Service) operationState(id string, cancel bool) (*provision, ProvisionOperation, error) {
	s.mu.Lock()
	op := s.operations[id]
	if op == nil || s.expired(op) {
		s.mu.Unlock()
		if op != nil {
			s.evictExpired(op)
		}
		return nil, ProvisionOperation{}, workspace.ErrOperationNotFound
	}
	if cancel && op.cancel != nil {
		op.cancel()
	}
	value := op.value
	s.mu.Unlock()
	return op, value, nil
}

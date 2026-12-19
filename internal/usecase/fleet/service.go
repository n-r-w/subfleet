package fleet

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Service coordinates cancellation without owning execution state.
type Service struct{ execution Execution }

var _ workbench.Fleet = (*Service)(nil)

// New constructs the branch coordinator.
func New(e Execution) *Service { return &Service{execution: e} }

// Preview resolves current active work under a managed target.
func (s *Service) Preview(ctx context.Context, target branch.Target) (branch.Scope, error) {
	return s.execution.InspectBranch(ctx, target)
}

// Stop fans out only after successful durable admission.
func (s *Service) Stop(
	ctx context.Context,
	intent chat.Intent,
	reviewed branch.Scope,
) (chat.Receipt, branch.Scope, error) {
	receipt, scope, err := s.execution.Fence(ctx, intent, reviewed)
	if err == nil {
		s.interrupt(ctx, scope.Members)
	}
	return receipt, scope, err
}

// Restore resumes admitted operations, not failed interrupts awaiting an explicit retry.
func (s *Service) Restore(ctx context.Context) error {
	members, err := s.execution.Outstanding(ctx)
	if err == nil {
		s.interrupt(ctx, members)
	}
	return err
}

// interrupt cancels each fenced member without propagating the caller's request cancellation.
func (s *Service) interrupt(ctx context.Context, members []branch.Node) {
	for _, member := range members {
		s.execution.InterruptMember(context.WithoutCancel(ctx), member)
	}
}

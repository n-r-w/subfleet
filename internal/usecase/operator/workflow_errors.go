package operator

import (
	"context"

	"github.com/samber/mo"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
)

// WorkflowErrors filters the bounded failure view without consulting current permissions.
func (s *Service) WorkflowErrors(
	ctx context.Context,
	in controller.SessionSelection,
) ([]controller.WorkflowError, error) {
	scope, err := s.resolveScope(ctx, in)
	if err != nil {
		return nil, err
	}
	var failures []controller.WorkflowError
	recent := s.workflows.RecentFailures()
	for i := range recent {
		f := &recent[i]
		if scope.includes(f.Origin) {
			failures = append(failures, controller.WorkflowError{
				Operation:   f.Operation,
				Message:     f.Cause.Error(),
				OccurredAt:  f.OccurredAt,
				Initiator:   mo.EmptyableToOption(f.Origin.Initiator),
				PhysicalCWD: mo.EmptyableToOption(f.Origin.PhysicalCWD),
				SessionID:   f.SessionID,
				RunID:       f.RunID,
			})
		}
	}
	return failures, nil
}

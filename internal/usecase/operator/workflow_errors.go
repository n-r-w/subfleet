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
	locationScope := Scope{
		Root:         scope.Root,
		GitCommonDir: scope.GitCommonDir,
		Initiator:    mo.None[string](),
	}
	sessionVisible := make(map[string]bool)
	var failures []controller.WorkflowError
	recent := s.workflows.RecentFailures()
	for i := range recent {
		f := &recent[i]
		visible, visErr := s.workflowFailureVisible(ctx, scope, locationScope, f, sessionVisible)
		if visErr != nil {
			return nil, visErr
		}
		if visible {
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

// workflowFailureVisible checks whether a workflow failure matches the initiator and location scope,
// falling back to session history visibility for cross-repo delegated sessions.
func (s *Service) workflowFailureVisible(
	ctx context.Context,
	scope Scope,
	locationScope Scope,
	f *WorkflowFailure,
	cache map[string]bool,
) (bool, error) {
	if name, ok := scope.Initiator.Get(); ok && name != f.Origin.Initiator {
		return false, nil
	}
	if scope.includes(f.Origin) {
		return true, nil
	}
	sessionID, ok := f.SessionID.Get()
	if !ok {
		return false, nil
	}
	if cached, found := cache[sessionID]; found {
		return cached, nil
	}
	boundary, err := s.repo.FindHistoryBoundary(ctx, sessionID, locationScope)
	if err != nil {
		return false, err
	}
	visible := boundary.IsSome()
	cache[sessionID] = visible
	return visible, nil
}

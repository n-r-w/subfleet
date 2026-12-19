package workflow

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// selected requires an owned active run at the caller's observed revision.
func (s *Service) selected(ctx context.Context, actor delegation.Identity, selection mcp.Selection) (Record, error) {
	record, err := s.load(ctx, actor, selection.ID)
	if err != nil {
		return Record{}, err
	}
	if record.Run.Status != workflow.Active || record.Run.Revision != selection.Revision {
		return Record{}, refused(workflow.ErrRevisionChanged, mo.Some(record.Run))
	}
	return record, nil
}

// Transition applies a move under the saved graph, independent of the current definition.
func (s *Service) Transition(
	ctx context.Context,
	caller mcp.WorkflowCaller,
	in mcp.Move,
) (mcp.WorkflowTransition, error) {
	record, err := s.selected(ctx, caller.Identity, in.Run)
	if err != nil {
		return mcp.WorkflowTransition{}, err
	}
	from := record.Run.Stage()
	first, err := record.Run.Move(in.To, in.Basis, in.Ground)
	if err != nil {
		return mcp.WorkflowTransition{}, refused(err, mo.Some(record.Run))
	}
	event := workflow.NewTransitionEvent(record.Run, from)
	if saveErr := s.save(ctx, caller, record, event, mo.None[workflow.Run]()); saveErr != nil {
		return mcp.WorkflowTransition{}, saveErr
	}
	return mcp.WorkflowTransition{
		Run:        record.Run,
		FirstVisit: first,
	}, nil
}

// Exit closes one active run without altering any other task.
func (s *Service) Exit(
	ctx context.Context,
	caller mcp.WorkflowCaller,
	in mcp.Selection,
	reason string,
) (workflow.Run, error) {
	record, err := s.selected(ctx, caller.Identity, in)
	if err != nil {
		return workflow.Run{}, err
	}
	if err = record.Run.Exit(reason); err != nil {
		return workflow.Run{}, refused(err, mo.Some(record.Run))
	}
	event := workflow.NewExitEvent(record.Run)
	if saveErr := s.save(ctx, caller, record, event, mo.None[workflow.Run]()); saveErr != nil {
		return workflow.Run{}, saveErr
	}
	return record.Run, nil
}

// save re-reads the winner after a lost race instead of presenting uncommitted state.
func (s *Service) save(
	ctx context.Context,
	caller mcp.WorkflowCaller,
	record Record,
	event workflow.Event,
	next mo.Option[workflow.Run],
) error {
	actor := caller.Identity
	actor.Origin = record.Origin
	saved, err := s.repo.Save(ctx, ownerOf(actor), record, Change{
		Event:    event,
		CallID:   caller.CallID,
		Resident: caller.Resident,
	}, next)
	if err != nil {
		return s.failure(ctx, opSave, actor, record.Run.ID, err, workflow.ErrWorkflowSave)
	}
	if saved {
		s.publish(caller)
		return nil
	}
	current, err := s.Inspect(ctx, actor, record.Run.ID)
	if err != nil {
		return err
	}
	return refused(workflow.ErrRevisionChanged, mo.Some(current))
}

// publish wakes readers only after the originating transaction has committed.
func (s *Service) publish(caller mcp.WorkflowCaller) {
	owner := caller.Identity.SessionID
	if caller.CallID.IsSome() {
		owner = caller.Identity.OrchestratorID
	}
	s.live.WorkflowCommitted(owner)
}

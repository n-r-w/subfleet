package workflow

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// selected requires an owned active run at the caller's observed revision.
func (s *Service) selected(ctx context.Context, actor session.Identity, selection mcp.Selection) (Record, error) {
	record, err := s.load(ctx, actor, selection.ID)
	if err != nil {
		return Record{}, err
	}
	if record.Run.Status != workflow.Active || record.Run.Revision != selection.Revision {
		return Record{}, refused(mcp.ErrRevisionChanged, mo.Some(record.Run))
	}
	return record, nil
}

// Transition applies a move under the saved graph, independent of the current definition.
func (s *Service) Transition(ctx context.Context, actor session.Identity, in mcp.Move) (workflow.Run, bool, error) {
	record, err := s.selected(ctx, actor, in.Run)
	if err != nil {
		return workflow.Run{}, false, err
	}
	first, err := record.Run.Move(in.To, in.Basis, in.Ground)
	if err != nil {
		return workflow.Run{}, false, refused(err, mo.Some(record.Run))
	}
	if saveErr := s.save(ctx, actor, record, mo.None[workflow.Run]()); saveErr != nil {
		return workflow.Run{}, false, saveErr
	}
	return record.Run, first, nil
}

// Exit closes one active run without altering any other task.
func (s *Service) Exit(
	ctx context.Context,
	actor session.Identity,
	in mcp.Selection,
	reason string,
) (workflow.Run, error) {
	record, err := s.selected(ctx, actor, in)
	if err != nil {
		return workflow.Run{}, err
	}
	if err = record.Run.Exit(reason); err != nil {
		return workflow.Run{}, refused(err, mo.Some(record.Run))
	}
	if saveErr := s.save(ctx, actor, record, mo.None[workflow.Run]()); saveErr != nil {
		return workflow.Run{}, saveErr
	}
	return record.Run, nil
}

// save re-reads the winner after a lost race instead of presenting uncommitted state.
func (s *Service) save(ctx context.Context, actor session.Identity, record Record, next mo.Option[workflow.Run]) error {
	actor.Origin = record.Origin
	saved, err := s.repo.Save(ctx, actor.SessionID, record, next)
	if err != nil {
		return s.failure(ctx, opSave, actor, record.Run.ID, err, mcp.ErrWorkflowSave)
	}
	if saved {
		return nil
	}
	current, err := s.Inspect(ctx, actor, record.Run.ID)
	if err != nil {
		return err
	}
	return refused(mcp.ErrRevisionChanged, mo.Some(current))
}

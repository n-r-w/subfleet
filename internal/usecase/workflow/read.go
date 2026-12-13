package workflow

import (
	"context"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Find locates active tasks by exact physical directory or delegated session.
func (s *Service) Find(ctx context.Context, actor session.Identity, cwd string) ([]mcp.Candidate, error) {
	if actor.SessionID.IsNone() {
		dir, err := s.dirs.ResolveWorkingDirectory(cwd)
		if err != nil {
			return nil, s.failure(ctx, opSearchDirectory, actor, "", err, mcp.ErrWorkflowDirectory)
		}
		actor.Origin.PhysicalCWD = dir
	}
	rows, err := s.repo.Find(ctx, actor)
	if err != nil {
		return nil, s.failure(ctx, opFind, actor, "", err, mcp.ErrWorkflowRead)
	}
	result := make([]mcp.Candidate, 0, len(rows))
	for _, row := range rows {
		result = append(result, mcp.Candidate(row))
	}
	return result, nil
}

// Inspect reads a saved definition without consulting current start permissions.
func (s *Service) Inspect(ctx context.Context, actor session.Identity, id string) (workflow.Run, error) {
	record, err := s.load(ctx, actor, id)
	return record.Run, err
}

// load returns the same refusal for an absent run and another owner's run.
func (s *Service) load(ctx context.Context, actor session.Identity, id string) (Record, error) {
	result, err := s.repo.Read(ctx, actor, id)
	record, found := result.Get()
	if err != nil {
		var knownID string
		if found {
			actor.Origin = record.Origin
			knownID = id
		}
		return Record{}, s.failure(ctx, opRead, actor, knownID, err, mcp.ErrWorkflowRead)
	}
	if !found {
		return Record{}, deny(mcp.ErrRunUnavailable)
	}
	return record, nil
}

// Guidance delivers the reserved activation on launch and the current run reference on enabled follow-ups.
func (s *Service) Guidance(
	ctx context.Context,
	id string,
	origin session.Origin,
	initial mo.Option[workflow.Run],
) (string, error) {
	if run, assigned := initial.Get(); assigned {
		text, err := s.activation(run)
		if err != nil {
			const operation = "present assignment"
			s.ReportWorkflowFailure(ctx, operation, origin, mo.Some(id), run.ID, err)
			return "", err
		}
		const instruction = "Pass session_token in every Subfleet tool call. " +
			"This workflow is active. Follow stage.prompt and any shared_prompt: %s | "
		return fmt.Sprintf(instruction, text), nil
	}
	if !s.catalog.WorkflowCatalog().Enabled() {
		return "", nil
	}
	active, err := s.repo.Current(ctx, id)
	if err != nil {
		s.ReportWorkflowFailure(ctx, opFollowUp, origin, mo.Some(id), "", err)
		return "", err
	}
	if run, ok := active.Get(); ok {
		const inspect = "Before acting, use workflow_inspect with run_id=%s and your session_token. | "
		return fmt.Sprintf(inspect, run), nil
	}
	return "", nil
}

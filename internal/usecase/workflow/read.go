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
			return nil, s.failure(ctx, opSearchDirectory, actor, "", err, badDirectory)
		}
		actor.Origin.PhysicalCWD = dir
	}
	rows, err := s.repo.Find(ctx, actor)
	if err != nil {
		return nil, s.failure(ctx, opFind, actor, "", err, readFailure)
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
		return Record{}, s.failure(ctx, opRead, actor, knownID, err, readFailure)
	}
	if !found {
		return Record{}, deny(unavailable)
	}
	return record, nil
}

// FollowUp supplies a reference, never an implicit move or new assignment.
func (s *Service) FollowUp(ctx context.Context, id string, origin session.Origin) (string, error) {
	if !s.catalog.WorkflowCatalog().Enabled() {
		return "", nil
	}
	active, err := s.repo.Current(ctx, id)
	if err != nil {
		actor := session.Identity{
			Agent:     "",
			SessionID: mo.Some(id),
			Origin:    origin,
			Depth:     0,
		}
		s.report(ctx, opFollowUp, actor, "", err)
		return "", err
	}
	if run, ok := active.Get(); ok {
		const inspect = "Before acting, use workflow_inspect with run_id=%s and your session_token. | "
		return fmt.Sprintf(inspect, run), nil
	}
	return "", nil
}

package workflow

import (
	"context"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
)

// ownerOf extracts the workflow ownership scope from the verified caller identity.
func ownerOf(actor session.Identity) Owner {
	return Owner{
		SessionID:      actor.SessionID,
		OrchestratorID: actor.OrchestratorID,
	}
}

// Find locates active tasks for the verified orchestrator (optionally filtered by directory) or delegated session.
func (s *Service) Find(ctx context.Context, actor session.Identity, cwd string) ([]mcp.Candidate, error) {
	rows, err := s.findCandidates(ctx, actor, cwd)
	if err != nil {
		return nil, err
	}
	result := make([]mcp.Candidate, 0, len(rows))
	for _, row := range rows {
		result = append(result, mcp.Candidate(row))
	}
	return result, nil
}

// FindActiveRuns locates active tasks for hook restoration without coupling hooks to MCP DTOs.
func (s *Service) FindActiveRuns(ctx context.Context, actor session.Identity, cwd string) ([]hook.Candidate, error) {
	rows, err := s.findCandidates(ctx, actor, cwd)
	if err != nil {
		return nil, err
	}
	result := make([]hook.Candidate, 0, len(rows))
	for _, row := range rows {
		result = append(result, hook.Candidate(row))
	}
	return result, nil
}

// findCandidates resolves the optional directory filter and reads candidate runs from storage.
func (s *Service) findCandidates(ctx context.Context, actor session.Identity, cwd string) ([]Candidate, error) {
	physicalCWD := mo.None[string]()
	if actor.SessionID.IsNone() && cwd != "" {
		dir, err := s.dirs.ResolveWorkingDirectory(cwd)
		if err != nil {
			return nil, s.failure(ctx, opSearchDirectory, actor, "", err, mcp.ErrWorkflowDirectory)
		}
		actor.Origin.PhysicalCWD = dir
		physicalCWD = mo.Some(dir)
	}
	rows, err := s.repo.Find(ctx, ownerOf(actor), physicalCWD)
	if err != nil {
		if actor.SessionID.IsNone() && actor.Origin.PhysicalCWD != "" {
			// Git scopes operator diagnostics only. A failed lookup must not replace the search error.
			if git, gitErr := s.dirs.ResolveGitCommonDir(ctx, actor.Origin.PhysicalCWD); gitErr == nil {
				actor.Origin.GitCommonDir = git
			}
		}
		return nil, s.failure(ctx, opFind, actor, "", err, mcp.ErrWorkflowRead)
	}
	return rows, nil
}

// Inspect reads a saved definition without consulting current start permissions.
func (s *Service) Inspect(ctx context.Context, actor session.Identity, id string) (workflow.Run, error) {
	record, err := s.load(ctx, actor, id)
	return record.Run, err
}

// load returns the same refusal for an absent run and another owner's run.
func (s *Service) load(ctx context.Context, actor session.Identity, id string) (Record, error) {
	result, err := s.repo.Read(ctx, ownerOf(actor), id)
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

// Guidance supplies the pinned activation until delivery, then a reference to the current active run.
func (s *Service) Guidance(
	ctx context.Context,
	id string,
	origin session.Origin,
	initial mo.Option[workflow.Run],
) (string, error) {
	if run, assigned := initial.Get(); assigned {
		return s.assignmentGuidance(ctx, id, origin, run)
	}
	if !s.catalog.WorkflowCatalog().Enabled() {
		return "", nil
	}
	for {
		active, deferred, err := s.repo.Current(ctx, id)
		if err != nil {
			s.ReportWorkflowFailure(ctx, opFollowUp, origin, mo.Some(id), "", err)
			return "", err
		}
		runID, ok := active.Get()
		if !ok {
			return "", nil
		}
		if !deferred {
			const inspect = "Before acting, use workflow_inspect with run_id=%s. | "
			return fmt.Sprintf(inspect, runID), nil
		}
		saved, err := s.repo.Read(ctx, Owner{
			SessionID:      mo.Some(id),
			OrchestratorID: mo.None[string](),
		}, runID)
		record, found := saved.Get()
		if err == nil && !found {
			err = mcp.ErrRunUnavailable
		}
		if err != nil {
			s.ReportWorkflowFailure(ctx, opFollowUp, origin, mo.Some(id), runID, err)
			return "", err
		}
		if record.Run.Status == workflow.Active {
			return s.assignmentGuidance(ctx, id, origin, record.Run)
		}
		// The assignment closed between reads. Only its ID can be deferred, so the next lookup is final.
	}
}

// assignmentGuidance presents the saved assignment with its full map and current stage.
func (s *Service) assignmentGuidance(
	ctx context.Context, id string, origin session.Origin, run workflow.Run,
) (string, error) {
	text, err := s.activation(run)
	if err != nil {
		const operation = "present assignment"
		s.ReportWorkflowFailure(ctx, operation, origin, mo.Some(id), run.ID, err)
		return "", err
	}
	const instruction = "This workflow is active. Follow stage.prompt and any shared_prompt: %s | "
	return fmt.Sprintf(instruction, text), nil
}

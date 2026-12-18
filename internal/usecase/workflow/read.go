package workflow

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// ownerOf extracts the workflow ownership scope from the verified caller identity.
func ownerOf(actor delegation.Identity) Owner {
	return Owner{
		SessionID:      actor.SessionID,
		OrchestratorID: actor.OrchestratorID,
	}
}

// Find locates active tasks for the verified orchestrator (optionally filtered by directory) or delegated session.
func (s *Service) Find(ctx context.Context, actor delegation.Identity, cwd string) ([]mcp.Candidate, error) {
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
func (s *Service) FindActiveRuns(ctx context.Context, actor delegation.Identity, cwd string) ([]hook.Candidate, error) {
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
func (s *Service) findCandidates(ctx context.Context, actor delegation.Identity, cwd string) ([]Candidate, error) {
	physicalCWD := mo.None[string]()
	if actor.SessionID.IsNone() && cwd != "" {
		dir, err := s.dirs.ResolveWorkingDirectory(cwd)
		if err != nil {
			return nil, s.failure(ctx, opSearchDirectory, actor, "", err, workflow.ErrWorkflowDirectory)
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
		return nil, s.failure(ctx, opFind, actor, "", err, workflow.ErrWorkflowRead)
	}
	return rows, nil
}

// Inspect reads a saved definition without consulting current start permissions.
func (s *Service) Inspect(ctx context.Context, actor delegation.Identity, id string) (workflow.Run, error) {
	record, err := s.load(ctx, actor, id)
	return record.Run, err
}

// load returns the same refusal for an absent run and another owner's run.
func (s *Service) load(ctx context.Context, actor delegation.Identity, id string) (Record, error) {
	result, err := s.repo.Read(ctx, ownerOf(actor), id)
	record, found := result.Get()
	if err != nil {
		var knownID string
		if found {
			actor.Origin = record.Origin
			knownID = id
		}
		return Record{}, s.failure(ctx, opRead, actor, knownID, err, workflow.ErrWorkflowRead)
	}
	if !found {
		return Record{}, deny(workflow.ErrRunUnavailable)
	}
	return record, nil
}

// PrepareWorkflow starts the selected graph without writing outside the reservation.
func (*Service) PrepareWorkflow(def workflow.Definition) workflow.Run { return def.Start() }

// ManagedGuidance always consults the owner's saved definition, even after grant removal.
func (s *Service) ManagedGuidance(ctx context.Context, id string) (string, error) {
	owner := Owner{
		SessionID:      mo.None[string](),
		OrchestratorID: mo.Some(id),
	}
	rows, err := s.repo.Find(ctx, owner, mo.None[string]())
	if err != nil || len(rows) == 0 {
		return "", err
	}
	saved, err := s.repo.Read(ctx, owner, rows[0].ID)
	if err != nil {
		return "", err
	}
	record, ok := saved.Get()
	if !ok || record.Run.Status != workflow.Active {
		return "", workflow.ErrRunUnavailable
	}
	return s.activation.Activation(record.Run)
}

// Guidance supplies the pinned activation until delivery, then a reference to the current active run.
func (s *Service) Guidance(
	ctx context.Context,
	id string,
	origin delegation.Origin,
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
			return s.activation.FollowUp(runID), nil
		}
		saved, err := s.repo.Read(ctx, Owner{
			SessionID:      mo.Some(id),
			OrchestratorID: mo.None[string](),
		}, runID)
		record, found := saved.Get()
		if err == nil && !found {
			err = workflow.ErrRunUnavailable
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
	ctx context.Context, id string, origin delegation.Origin, run workflow.Run,
) (string, error) {
	text, err := s.activation.Activation(run)
	if err != nil {
		const operation = "present assignment"
		s.ReportWorkflowFailure(ctx, operation, origin, mo.Some(id), run.ID, err)
		return "", err
	}
	return text, nil
}

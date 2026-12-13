package workflow

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Activate starts independent work or replaces only the named run.
func (s *Service) Activate(ctx context.Context, actor session.Identity, in mcp.Activation) (workflow.Run, error) {
	if selection, ok := in.Replace.Get(); ok {
		return s.replace(ctx, actor, in, selection)
	}
	key := in.StartKey.OrEmpty()
	existing, err := s.retry(ctx, actor, in, key)
	if err != nil || existing.IsSome() {
		return existing.OrEmpty(), err
	}
	def, ok := in.Catalog.Lookup(actor.Agent, actor.SessionID.IsSome(), in.WorkflowID)
	if !ok {
		return workflow.Run{}, deny(forbidden)
	}
	if actor.SessionID.IsNone() {
		dir := in.CWD.OrEmpty()
		physical, resolveErr := s.dirs.ResolveWorkingDirectory(dir)
		if resolveErr != nil {
			return workflow.Run{}, s.failure(ctx, opStartDirectory, actor, "", resolveErr, badDirectory)
		}
		actor.Origin = session.Origin{
			Initiator:    actor.Agent,
			CWD:          dir,
			PhysicalCWD:  physical,
			GitCommonDir: mo.None[string](),
		}
		git, gitErr := s.dirs.ResolveGitCommonDir(ctx, physical)
		if gitErr != nil {
			return workflow.Run{}, s.failure(ctx, opGit, actor, "", gitErr, startFailure)
		}
		actor.Origin.GitCommonDir = git
	}
	run := def.Start()
	created, err := s.repo.Create(ctx, actor, key, run)
	if err != nil {
		return workflow.Run{}, s.failure(ctx, opActivate, actor, run.ID, err, startFailure)
	}
	if created {
		return run, nil
	}
	// Only a competing key or active-session constraint can decline the insert.
	winner, err := s.retry(ctx, actor, in, key)
	if err != nil || winner.IsSome() {
		return winner.OrEmpty(), err
	}
	const busy = "This session already has an active run. " +
		"Use workflow_find and workflow_inspect before replacing it."
	return workflow.Run{}, deny(busy)
}

// retry compares the original spelling, never a newly resolved directory or current grants.
func (s *Service) retry(
	ctx context.Context,
	actor session.Identity,
	in mcp.Activation,
	key string,
) (mo.Option[workflow.Run], error) {
	result, err := s.repo.Started(ctx, actor, key)
	record, found := result.Get()
	if err != nil {
		if found {
			actor.Origin = record.Origin
		}
		return mo.None[workflow.Run](), s.failure(ctx, opRetry, actor, record.Run.ID, err, startFailure)
	}
	if !found {
		return mo.None[workflow.Run](), nil
	}
	if in.WorkflowID != record.Run.Definition.ID ||
		(actor.SessionID.IsNone() && in.CWD.OrEmpty() != record.Origin.CWD) {
		const conflict = "Conflicting start_key. For a retry, use the original arguments. " +
			"Use a new key only for a new task."
		return mo.None[workflow.Run](), deny(conflict)
	}
	return mo.Some(record.Run), nil
}

// replace keeps the original workspace even if the request supplies another one.
func (s *Service) replace(
	ctx context.Context,
	actor session.Identity,
	in mcp.Activation,
	sel mcp.Selection,
) (workflow.Run, error) {
	record, err := s.selected(ctx, actor, sel)
	if err != nil {
		return workflow.Run{}, err
	}
	if record.Run.Definition.ID == in.WorkflowID {
		const same = "cannot replace a run with the same workflow"
		return workflow.Run{}, refused(same, mo.Some(record.Run))
	}
	def, ok := in.Catalog.Lookup(actor.Agent, actor.SessionID.IsSome(), in.WorkflowID)
	if !ok {
		return workflow.Run{}, deny(forbidden)
	}
	next := record.Run.Replace(def)
	if saveErr := s.save(ctx, actor, record, mo.Some(next)); saveErr != nil {
		return workflow.Run{}, saveErr
	}
	return next, nil
}

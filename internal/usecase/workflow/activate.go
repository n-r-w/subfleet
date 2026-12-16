package workflow

import (
	"context"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Activate starts independent work or replaces only the named run.
func (s *Service) Activate(ctx context.Context, actor session.Identity, in mcp.Activation) (workflow.Run, error) {
	if selection, ok := in.Replace.Get(); ok {
		return s.replace(ctx, actor, in, selection)
	}
	def, ok := in.Catalog.Lookup(actor.Agent, in.WorkflowID)
	if !ok {
		return workflow.Run{}, deny(workflow.ErrWorkflowForbidden)
	}
	if actor.SessionID.IsNone() {
		dir := in.CWD.OrEmpty()
		physical, resolveErr := s.dirs.ResolveWorkingDirectory(dir)
		if resolveErr != nil {
			return workflow.Run{}, s.failure(
				ctx,
				opStartDirectory,
				actor,
				"",
				resolveErr,
				workflow.ErrWorkflowDirectory,
			)
		}
		actor.Origin = session.Origin{
			Initiator:    actor.Agent,
			CWD:          dir,
			PhysicalCWD:  physical,
			GitCommonDir: mo.None[string](),
		}
		git, gitErr := s.dirs.ResolveGitCommonDir(ctx, physical)
		if gitErr != nil {
			return workflow.Run{}, s.failure(ctx, opGit, actor, "", gitErr, workflow.ErrWorkflowStart)
		}
		actor.Origin.GitCommonDir = git
	}
	description := strings.TrimSpace(in.Description.OrEmpty())
	run := def.Start()
	created, err := s.repo.Create(ctx, ownerOf(actor), actor.Origin, description, run)
	if err != nil {
		return workflow.Run{}, s.failure(ctx, opActivate, actor, run.ID, err, workflow.ErrWorkflowStart)
	}
	if created {
		s.emitSessionEvent(ctx, actor.SessionID, workflow.NewStartEvent(run, workflow.EventActivate))
		return run, nil
	}
	return workflow.Run{}, deny(workflow.ErrActiveRun)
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
		return workflow.Run{}, refused(workflow.ErrSameWorkflow, mo.Some(record.Run))
	}
	def, ok := in.Catalog.Lookup(actor.Agent, in.WorkflowID)
	if !ok {
		return workflow.Run{}, deny(workflow.ErrWorkflowForbidden)
	}
	next := record.Run.Replace(def)
	nextDesc := strings.TrimSpace(in.Description.OrEmpty())
	if nextDesc == "" {
		nextDesc = record.Description
	}
	event := workflow.NewReplaceEvent(record.Run, next)
	if saveErr := s.save(ctx, actor, record, event, mo.Some(Successor{
		Run:         next,
		Description: nextDesc,
	})); saveErr != nil {
		return workflow.Run{}, saveErr
	}
	s.emitSessionEvent(ctx, actor.SessionID, event)
	return next, nil
}

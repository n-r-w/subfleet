package workflow

import (
	"context"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Activate starts independent work or replaces only the named run.
func (s *Service) Activate(ctx context.Context, caller mcp.WorkflowCaller, in mcp.Activation) (workflow.Run, error) {
	actor := caller.Identity
	if selection, ok := in.Replace.Get(); ok {
		return s.replace(ctx, caller, in, selection)
	}
	def, ok := in.Catalog.Lookup(actor.Agent, in.WorkflowID)
	if !ok {
		return workflow.Run{}, deny(workflow.ErrWorkflowForbidden)
	}
	if actor.SessionID.IsNone() && mcp.CallID(ctx) == "" {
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
		actor.Origin = delegation.Origin{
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
	event := workflow.NewStartEvent(run, workflow.EventActivate)
	record := Record{
		Origin:      actor.Origin,
		Description: description,
		Run:         run,
	}
	created, err := s.repo.Create(ctx, ownerOf(actor), record, Change{
		Event:    event,
		Resident: caller.Resident,
	})
	if err != nil {
		return workflow.Run{}, s.failure(ctx, opActivate, actor, run.ID, err, workflow.ErrWorkflowStart)
	}
	if !created {
		return workflow.Run{}, deny(workflow.ErrActiveRun)
	}
	s.publish(caller)
	return run, nil
}

// replace keeps the original workspace even if the request supplies another one.
func (s *Service) replace(
	ctx context.Context,
	caller mcp.WorkflowCaller,
	in mcp.Activation,
	sel mcp.Selection,
) (workflow.Run, error) {
	actor := caller.Identity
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
	if saveErr := s.save(ctx, caller, record, event, mo.Some(Successor{
		Run:         next,
		Description: nextDesc,
	})); saveErr != nil {
		return workflow.Run{}, saveErr
	}
	return next, nil
}

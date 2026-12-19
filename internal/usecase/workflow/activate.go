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
	if dir, resolve := in.CWD.Get(); resolve {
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
	run := def.Start()
	run.TaskDescription = strings.TrimSpace(in.Description.OrEmpty())
	event := workflow.NewStartEvent(run, workflow.EventActivate)
	record := Record{
		Origin: actor.Origin,
		Run:    run,
	}
	created, err := s.repo.Create(ctx, ownerOf(actor), record, Change{
		Event:    event,
		CallID:   caller.CallID,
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
	def, ok := in.Catalog.Lookup(actor.Agent, in.WorkflowID)
	if !ok {
		// An owned run still gets its same-workflow refusal after grant removal.
		if checkErr := record.Run.CheckReplacement(in.WorkflowID); checkErr != nil {
			return workflow.Run{}, refused(checkErr, mo.Some(record.Run))
		}
		return workflow.Run{}, deny(workflow.ErrWorkflowForbidden)
	}
	next, err := record.Run.Replace(def, in.Description)
	if err != nil {
		return workflow.Run{}, refused(err, mo.Some(record.Run))
	}
	event := workflow.NewReplaceEvent(record.Run, next)
	if saveErr := s.save(ctx, caller, record, event, mo.Some(next)); saveErr != nil {
		return workflow.Run{}, saveErr
	}
	return next, nil
}

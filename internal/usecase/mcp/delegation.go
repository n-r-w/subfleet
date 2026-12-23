package mcp

import (
	"context"

	"github.com/samber/mo"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// ListSubagents verifies the caller credential and returns currently available permitted subagents.
func (s *Service) ListSubagents(
	ctx context.Context,
	creds mcpcontroller.Caller,
) ([]mcpcontroller.Subagent, error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return nil, err
	}
	agents, err := s.catalog.ListSubagents(ctx, actor)
	if err != nil {
		return nil, err
	}
	return toControllerSubagents(agents), nil
}

// StartSubagent verifies the caller credential and launches a new owned subagent session.
func (s *Service) StartSubagent(
	ctx context.Context,
	creds mcpcontroller.Caller,
	req mcpcontroller.StartRequest,
) (_ string, err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return "", err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, invocation(delegation.Start))
	if err != nil {
		return "", err
	}
	defer func() { s.finishCall(ctx, call, mo.None[WaitResult](), err) }()
	return s.sessions.Start(ctx, call, actor, StartRequest(req))
}

// SendSubagent verifies the caller credential and delivers a follow-up message to an owned session.
func (s *Service) SendSubagent(
	ctx context.Context,
	creds mcpcontroller.Caller,
	localID, message string,
) (err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, Invocation{
		Tool:     delegation.Send,
		LocalIDs: []string{localID},
		Timeout:  0,
	})
	if err != nil {
		return err
	}
	defer func() { s.finishCall(ctx, call, mo.None[WaitResult](), err) }()
	return s.sessions.Send(ctx, call, localID, message)
}

// StopSubagent verifies the caller credential and stops an owned subagent session.
func (s *Service) StopSubagent(
	ctx context.Context,
	creds mcpcontroller.Caller,
	localID string,
) (_ execution.Outcome, err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return "", err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, Invocation{
		Tool:     delegation.Stop,
		LocalIDs: []string{localID},
		Timeout:  0,
	})
	if err != nil {
		return "", err
	}
	defer func() { s.finishCall(ctx, call, mo.None[WaitResult](), err) }()
	return s.sessions.Stop(ctx, actor.OrchestratorID.OrEmpty(), localID)
}

// SubagentStatus verifies the caller credential and reads owned session status views.
func (s *Service) SubagentStatus(
	ctx context.Context,
	creds mcpcontroller.Caller,
	localID string,
) ([]delegation.View, error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return nil, err
	}
	return s.status.Status(ctx, actor.OrchestratorID.OrEmpty(), localID)
}

// WaitSubagents verifies the caller credential and observes owned subagent sessions until settled or timed out.
func (s *Service) WaitSubagents(
	ctx context.Context,
	creds mcpcontroller.Caller,
	req mcpcontroller.WaitRequest,
	onProgress func(context.Context, mcpcontroller.WaitProgress),
) (_ mcpcontroller.WaitResult, err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	policy := creds.WaitPolicy
	if actor.SessionID.IsSome() {
		policy = policy.Tighten(s.catalog.WaitPolicy(actor).Max())
	}
	timeout, err := policy.Resolve(req.Timeout)
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, Invocation{
		Tool:     delegation.Wait,
		LocalIDs: req.LocalIDs,
		Timeout:  timeout,
	})
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	var result WaitResult
	defer func() { s.finishCall(ctx, call, mo.TupleToOption(result, err == nil), err) }()
	var progress func(context.Context, WaitProgress)
	if onProgress != nil {
		progress = func(progressCtx context.Context, update WaitProgress) {
			onProgress(progressCtx, mcpcontroller.WaitProgress(update))
		}
	}
	result, err = s.status.Wait(ctx, call.Owner, WaitRequest{
		LocalIDs: req.LocalIDs,
		Timeout:  timeout,
	}, progress)
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	return mcpcontroller.WaitResult(result), nil
}

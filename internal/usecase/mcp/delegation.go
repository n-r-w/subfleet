package mcp

import (
	"context"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// ListSubagents verifies the caller credential and returns currently available permitted subagents.
func (s *Service) ListSubagents(
	ctx context.Context,
	creds delegation.Credentials,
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
	creds delegation.Credentials,
	req mcpcontroller.StartRequest,
) (_ string, err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return "", err
	}
	ctx, err = s.beginCall(ctx, &actor, invocation(delegation.Start))
	if err != nil {
		return "", err
	}
	defer func() { s.finishCall(ctx, actor, WaitResult{}, err) }()
	return s.sessions.Start(ctx, actor.OrchestratorID.OrEmpty(), actor, StartRequest(req))
}

// SendSubagent verifies the caller credential and delivers a follow-up message to an owned session.
func (s *Service) SendSubagent(
	ctx context.Context,
	creds delegation.Credentials,
	localID, message string,
) (err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return err
	}
	ctx, err = s.beginCall(ctx, &actor, Invocation{
		Tool:     delegation.Send,
		LocalIDs: []string{localID},
		Any:      false,
		Timeout:  0,
	})
	if err != nil {
		return err
	}
	defer func() { s.finishCall(ctx, actor, WaitResult{}, err) }()
	return s.sessions.Send(ctx, actor.OrchestratorID.OrEmpty(), localID, message)
}

// StopSubagent verifies the caller credential and stops an owned subagent session.
func (s *Service) StopSubagent(
	ctx context.Context,
	creds delegation.Credentials,
	localID string,
) (execution.Outcome, error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return "", err
	}
	return s.sessions.Stop(ctx, actor.OrchestratorID.OrEmpty(), localID)
}

// SubagentStatus verifies the caller credential and reads owned session status views.
func (s *Service) SubagentStatus(
	ctx context.Context,
	creds delegation.Credentials,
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
	creds delegation.Credentials,
	req mcpcontroller.WaitRequest,
	onProgress func(context.Context, mcpcontroller.WaitProgress),
) (_ mcpcontroller.WaitResult, err error) {
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	ctx, err = s.beginCall(ctx, &actor, Invocation{
		Tool:     delegation.Wait,
		LocalIDs: req.LocalIDs,
		Any:      req.Any,
		Timeout:  req.Timeout,
	})
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	var result WaitResult
	defer func() { s.finishCall(ctx, actor, result, err) }()
	var progress func(context.Context, WaitProgress)
	if onProgress != nil {
		progress = func(progressCtx context.Context, update WaitProgress) {
			onProgress(progressCtx, mcpcontroller.WaitProgress(update))
		}
	}
	result, err = s.status.Wait(ctx, actor.OrchestratorID.OrEmpty(), WaitRequest(req), progress)
	if err != nil {
		return mcpcontroller.WaitResult{}, err
	}
	return mcpcontroller.WaitResult(result), nil
}

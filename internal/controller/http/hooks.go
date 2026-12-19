package http

import (
	"context"
	"errors"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Hook endpoint error messages and final-stage transition guidance.
const (
	errHooksNotConfigured = "hook service is not configured"
	finalStageGuidance    = "Call workflow_exit with a reason when finished."
)

// PostHookSessionStart initializes startup credentials and catalogs for a client SessionStart hook.
func (s *Service) PostHookSessionStart(
	ctx context.Context,
	request operator.PostHookSessionStartRequestObject,
) (operator.PostHookSessionStartResponseObject, error) {
	if s.hooks == nil {
		return operator.PostHookSessionStart500JSONResponse{
			Error: errHooksNotConfigured,
		}, nil
	}
	rawSessionID := ""
	cwd := mo.None[string]()
	if request.Body != nil {
		if request.Body.SessionId != nil {
			rawSessionID = *request.Body.SessionId
		}
		if request.Body.Cwd != nil {
			cwd = mo.EmptyableToOption(strings.TrimSpace(*request.Body.Cwd))
		}
	}
	sessionID, err := parseHookSessionID(rawSessionID)
	if err != nil {
		return hookSessionStartBadRequest(err), nil
	}
	result, err := s.hooks.SessionStart(ctx, sessionID, cwd)
	if err != nil {
		return hookSessionStartError(err), nil
	}
	return operator.PostHookSessionStart200JSONResponse(toHookSessionStartResponse(result)), nil
}

// PostHookRestore resolves active workflow and subagent state after transcript compaction.
func (s *Service) PostHookRestore(
	ctx context.Context,
	request operator.PostHookRestoreRequestObject,
) (operator.PostHookRestoreResponseObject, error) {
	if s.hooks == nil {
		return operator.PostHookRestore500JSONResponse{
			Error: errHooksNotConfigured,
		}, nil
	}
	var rawSessionID, token string
	if request.Body != nil {
		if request.Body.SessionId != nil {
			rawSessionID = *request.Body.SessionId
		}
		if request.Body.OrchestratorToken != nil {
			token = *request.Body.OrchestratorToken
		}
	}
	sessionID, err := parseHookSessionID(rawSessionID)
	if err != nil {
		return hookRestoreBadRequest(err), nil
	}
	result, err := s.hooks.Restore(ctx, sessionID, token)
	if err != nil {
		return hookRestoreError(err), nil
	}
	return operator.PostHookRestore200JSONResponse(toHookRestoreResponse(result)), nil
}

// hookSessionStartBadRequest encodes a 400 response for invalid session-start input.
func hookSessionStartBadRequest(err error) operator.PostHookSessionStartResponseObject {
	return operator.PostHookSessionStart400JSONResponse{Error: err.Error()}
}

// hookSessionStartError maps a usecase error to a 403 or 500 response.
func hookSessionStartError(err error) operator.PostHookSessionStartResponseObject {
	if errors.Is(err, ErrHookForbidden) {
		return operator.PostHookSessionStart403JSONResponse{Error: err.Error()}
	}
	return operator.PostHookSessionStart500JSONResponse{Error: err.Error()}
}

// hookRestoreBadRequest encodes a 400 response for invalid restore input.
func hookRestoreBadRequest(err error) operator.PostHookRestoreResponseObject {
	return operator.PostHookRestore400JSONResponse{Error: err.Error()}
}

// hookRestoreError maps a usecase error to a 403 or 500 response.
func hookRestoreError(err error) operator.PostHookRestoreResponseObject {
	if errors.Is(err, ErrHookForbidden) {
		return operator.PostHookRestore403JSONResponse{Error: err.Error()}
	}
	return operator.PostHookRestore500JSONResponse{Error: err.Error()}
}

// parseHookSessionID validates an optional global Subfleet session ID.
func parseHookSessionID(raw string) (mo.Option[string], error) {
	if raw == "" {
		return mo.None[string](), nil
	}
	if !delegation.ValidID(raw) {
		return mo.None[string](), errors.New("invalid session_id")
	}
	return mo.Some(raw), nil
}

// toHookSessionStartResponse maps the usecase result into the generated OpenAPI model.
func toHookSessionStartResponse(res HookSessionStartResult) operator.HookSessionStartResponse {
	var token *string
	if res.OrchestratorToken != "" {
		token = &res.OrchestratorToken
	}
	return operator.HookSessionStartResponse{
		OrchestratorInstructions: mo.EmptyableToOption(res.OrchestratorInstructions).ToPointer(),
		OrchestratorToken:        token,
		Subagents:                toHookSubagents(res.Subagents),
		Workflows:                toHookWorkflows(res.Workflows),
	}
}

// toHookRestoreResponse maps the restore result into the generated OpenAPI model.
func toHookRestoreResponse(res HookRestoreResult) operator.HookRestoreResponse {
	var token *string
	if res.OrchestratorToken != "" {
		token = &res.OrchestratorToken
	}
	var runOut *operator.HookWorkflowRun
	if run, ok := res.WorkflowRun.Get(); ok {
		converted := toHookWorkflowRun(run)
		runOut = &converted
	}
	var sessions *[]operator.HookSubagentStatus
	if len(res.Sessions) > 0 {
		items := make([]operator.HookSubagentStatus, 0, len(res.Sessions))
		for _, sub := range res.Sessions {
			var desc *string
			if sub.Description != "" {
				d := sub.Description
				desc = &d
			}
			items = append(items, operator.HookSubagentStatus{
				SessionId:   sub.SessionID,
				Agent:       sub.Agent,
				Status:      sub.Status,
				Description: desc,
			})
		}
		sessions = &items
	}
	return operator.HookRestoreResponse{
		OrchestratorInstructions: mo.EmptyableToOption(res.OrchestratorInstructions).ToPointer(),
		OrchestratorToken:        token,
		Workflows:                toHookWorkflows(res.Workflows),
		Subagents:                toHookSubagents(res.Subagents),
		WorkflowRun:              runOut,
		Sessions:                 sessions,
	}
}

// toHookSubagents maps permitted subagent catalog entries into the OpenAPI slice pointer.
func toHookSubagents(in []HookSubagent) *[]operator.HookSubagent {
	if len(in) == 0 {
		return nil
	}
	items := make([]operator.HookSubagent, 0, len(in))
	for _, a := range in {
		items = append(items, operator.HookSubagent{
			Name:        a.Name,
			Description: a.Description,
		})
	}
	return &items
}

// toHookWorkflows maps permitted workflow catalog entries into the OpenAPI slice pointer.
func toHookWorkflows(in []HookWorkflow) *[]operator.HookWorkflow {
	if len(in) == 0 {
		return nil
	}
	items := make([]operator.HookWorkflow, 0, len(in))
	for _, wf := range in {
		items = append(items, operator.HookWorkflow{
			Id:          wf.ID,
			Description: wf.Description,
		})
	}
	return &items
}

// toHookWorkflowRun formats an active workflow run with full workflow_inspect detail.
func toHookWorkflowRun(run workflow.Run) operator.HookWorkflowRun {
	proj := run.ActiveStageProjection(true)
	edges := make([]operator.HookWorkflowEdge, 0, len(proj.Transitions))
	for _, edge := range proj.Transitions {
		grounds := make([]operator.HookWorkflowGround, 0, len(edge.Grounds))
		for _, g := range edge.Grounds {
			grounds = append(grounds, operator.HookWorkflowGround{
				Id:   g.ID,
				When: g.When,
			})
		}
		edges = append(edges, operator.HookWorkflowEdge{
			To:      edge.To,
			Type:    edge.Type,
			Grounds: grounds,
		})
	}

	var sharedPrompt *string
	if proj.SharedPrompt != "" {
		sp := proj.SharedPrompt
		sharedPrompt = &sp
	}
	var guidance *string
	if proj.FinalActive {
		g := finalStageGuidance
		guidance = &g
	}
	var goal *string
	if proj.Goal != "" {
		g := proj.Goal
		goal = &g
	}
	var prompt *string
	if proj.Prompt != "" {
		p := proj.Prompt
		prompt = &p
	}
	return operator.HookWorkflowRun{
		RunId:        run.ID,
		WorkflowId:   run.Definition.ID,
		Revision:     run.Revision,
		Status:       run.Status,
		SharedPrompt: sharedPrompt,
		Guidance:     guidance,
		Stage: operator.HookWorkflowStage{
			Id:          proj.ID,
			Goal:        goal,
			Prompt:      prompt,
			Final:       proj.Final,
			Transitions: edges,
		},
	}
}

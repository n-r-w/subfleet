// Package hookclient invokes the local Subfleet daemon's hook HTTP endpoints over loopback.
package hookclient

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/infra/loopbackhttp"
	"github.com/n-r-w/subfleet/internal/usecase/clienthook"
)

const (
	// defaultDaemonTimeout bounds hook calls so a slow or hung daemon never blocks a client.
	defaultDaemonTimeout = 2 * time.Second
)

// Client calls the local Subfleet daemon's generated hook HTTP endpoints.
type Client struct {
	client   *operator.ClientWithResponses
	setupErr error // setupErr stores a lazy endpoint or client construction failure.
}

var _ clienthook.DaemonClient = (*Client)(nil)

// New creates a direct loopback HTTP client without proxies or redirects.
// Malformed or non-loopback endpoints are stored lazily so hook execution can fail open cleanly.
func New(endpoint string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = defaultDaemonTimeout
	}
	target, err := loopbackhttp.ParseEndpoint(endpoint)
	if err != nil {
		return &Client{
			client:   nil,
			setupErr: err,
		}
	}
	httpClient := loopbackhttp.NewClient(loopbackhttp.ClientOptions{
		Timeout:               timeout,
		ResponseHeaderTimeout: 0,
		IdleConnTimeout:       loopbackhttp.DaemonIdleConnTimeout,
	})
	baseURL := strings.TrimRight(target.String(), "/")
	apiClient, err := operator.NewClientWithResponses(baseURL, operator.WithHTTPClient(httpClient))
	if err != nil {
		return &Client{
			client:   nil,
			setupErr: err,
		}
	}
	return &Client{
		client:   apiClient,
		setupErr: nil,
	}
}

// SessionStart requests startup credentials and catalogs from the daemon.
func (c *Client) SessionStart(
	ctx context.Context,
	req clienthook.SessionStartRequest,
) (clienthook.SessionStartResponse, error) {
	if c == nil {
		return clienthook.SessionStartResponse{}, errors.New("daemon endpoint is not configured")
	}
	if c.setupErr != nil {
		return clienthook.SessionStartResponse{}, c.setupErr
	}
	if c.client == nil {
		return clienthook.SessionStartResponse{}, errors.New("daemon endpoint is not configured")
	}

	var sessionID *string
	if id, ok := req.SessionID.Get(); ok {
		sessionID = &id
	}
	var cwd *string
	if trimmed := strings.TrimSpace(req.CWD); trimmed != "" {
		cwd = &trimmed
	}

	resp, err := c.client.PostHookSessionStartWithResponse(ctx, operator.HookSessionStartRequest{
		SessionId: sessionID,
		Cwd:       cwd,
	})
	if err != nil {
		return clienthook.SessionStartResponse{}, fmt.Errorf("call hook session-start: %w", err)
	}
	if resp.JSON200 == nil {
		return clienthook.SessionStartResponse{}, fmt.Errorf("hook session-start returned HTTP %d", resp.StatusCode())
	}
	return mapSessionStartResponse(*resp.JSON200), nil
}

// Restore requests active workflow and subagent state after context compaction.
func (c *Client) Restore(
	ctx context.Context,
	req clienthook.RestoreRequest,
) (clienthook.RestoreResponse, error) {
	if c == nil {
		return clienthook.RestoreResponse{}, errors.New("daemon endpoint is not configured")
	}
	if c.setupErr != nil {
		return clienthook.RestoreResponse{}, c.setupErr
	}
	if c.client == nil {
		return clienthook.RestoreResponse{}, errors.New("daemon endpoint is not configured")
	}

	var sessionID *string
	if id, ok := req.SessionID.Get(); ok {
		sessionID = &id
	}
	var tokenPtr *string
	if req.OrchestratorToken != "" {
		t := req.OrchestratorToken
		tokenPtr = &t
	}

	resp, err := c.client.PostHookRestoreWithResponse(ctx, operator.HookRestoreRequest{
		SessionId:         sessionID,
		OrchestratorToken: tokenPtr,
	})
	if err != nil {
		return clienthook.RestoreResponse{}, fmt.Errorf("call hook restore: %w", err)
	}
	if resp.JSON200 == nil {
		return clienthook.RestoreResponse{}, fmt.Errorf("hook restore returned HTTP %d", resp.StatusCode())
	}
	return mapRestoreResponse(*resp.JSON200), nil
}

// mapSessionStartResponse converts the generated session-start DTO to the usecase response type.
func mapSessionStartResponse(resp operator.HookSessionStartResponse) clienthook.SessionStartResponse {
	return clienthook.SessionStartResponse{
		OrchestratorInstructions: lo.FromPtr(resp.OrchestratorInstructions),
		OrchestratorToken:        lo.FromPtr(resp.OrchestratorToken),
		Subagents:                mapSubagents(lo.FromPtr(resp.Subagents)),
		Workflows:                mapWorkflows(lo.FromPtr(resp.Workflows)),
	}
}

// mapRestoreResponse converts the generated restore DTO to the usecase response type.
func mapRestoreResponse(resp operator.HookRestoreResponse) clienthook.RestoreResponse {
	run := mo.None[clienthook.WorkflowRun]()
	if resp.WorkflowRun != nil {
		run = mo.Some(mapWorkflowRun(*resp.WorkflowRun))
	}
	return clienthook.RestoreResponse{
		OrchestratorInstructions: lo.FromPtr(resp.OrchestratorInstructions),
		OrchestratorToken:        lo.FromPtr(resp.OrchestratorToken),
		Sessions:                 mapSessions(lo.FromPtr(resp.Sessions)),
		Subagents:                mapSubagents(lo.FromPtr(resp.Subagents)),
		WorkflowRun:              run,
		Workflows:                mapWorkflows(lo.FromPtr(resp.Workflows)),
	}
}

// mapSubagents converts generated hook subagent entries to usecase values.
func mapSubagents(in []operator.HookSubagent) []clienthook.Subagent {
	if len(in) == 0 {
		return nil
	}
	out := make([]clienthook.Subagent, 0, len(in))
	for _, s := range in {
		out = append(out, clienthook.Subagent{
			Name:        s.Name,
			Description: s.Description,
		})
	}
	return out
}

// mapWorkflows converts generated hook workflow entries to usecase values.
func mapWorkflows(in []operator.HookWorkflow) []clienthook.Workflow {
	if len(in) == 0 {
		return nil
	}
	out := make([]clienthook.Workflow, 0, len(in))
	for _, wf := range in {
		out = append(out, clienthook.Workflow{
			ID:          wf.Id,
			Description: wf.Description,
		})
	}
	return out
}

// mapSessions converts generated hook session statuses to usecase values.
func mapSessions(in []operator.HookSubagentStatus) []clienthook.SubagentStatus {
	if len(in) == 0 {
		return nil
	}
	out := make([]clienthook.SubagentStatus, 0, len(in))
	for _, s := range in {
		out = append(out, clienthook.SubagentStatus{
			SessionID:   s.SessionId,
			Agent:       s.Agent,
			Status:      s.Status,
			Description: lo.FromPtr(s.Description),
		})
	}
	return out
}

// mapWorkflowRun converts a generated hook workflow run to the usecase type.
func mapWorkflowRun(in operator.HookWorkflowRun) clienthook.WorkflowRun {
	return clienthook.WorkflowRun{
		RunID:        in.RunId,
		WorkflowID:   in.WorkflowId,
		Revision:     in.Revision,
		Status:       in.Status,
		SharedPrompt: lo.FromPtr(in.SharedPrompt),
		Stage:        mapWorkflowStage(in.Stage),
		Guidance:     lo.FromPtr(in.Guidance),
	}
}

// mapWorkflowStage converts a generated hook workflow stage and its edges to the usecase type.
func mapWorkflowStage(in operator.HookWorkflowStage) clienthook.WorkflowStage {
	var transitions []clienthook.WorkflowEdge
	if len(in.Transitions) > 0 {
		transitions = make([]clienthook.WorkflowEdge, 0, len(in.Transitions))
		for _, tr := range in.Transitions {
			var grounds []clienthook.WorkflowGround
			if len(tr.Grounds) > 0 {
				grounds = make([]clienthook.WorkflowGround, 0, len(tr.Grounds))
				for _, g := range tr.Grounds {
					grounds = append(grounds, clienthook.WorkflowGround{
						ID:   g.Id,
						When: g.When,
					})
				}
			}
			transitions = append(transitions, clienthook.WorkflowEdge{
				To:      tr.To,
				Type:    tr.Type,
				Grounds: grounds,
			})
		}
	}
	return clienthook.WorkflowStage{
		ID:          in.Id,
		Final:       in.Final,
		Goal:        lo.FromPtr(in.Goal),
		Prompt:      lo.FromPtr(in.Prompt),
		Transitions: transitions,
	}
}

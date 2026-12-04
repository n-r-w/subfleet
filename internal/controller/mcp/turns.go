package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet-go/internal/domain/session"
)

const (
	toolStart         = "start"  // toolStart submits the first turn.
	toolStatus        = "status" // toolStatus reads owner-scoped session state.
	toolWait          = "wait"   // toolWait observes owner-scoped results.
	startDescription  = "Start a subagent on a task in the background and return its session_id."
	statusDescription = "Show the status of one subagent session or list all your sessions."
	waitDescription   = "Wait for results from one or more subagents. When wait returns timed_out: true, " +
		"subagents are still running: call wait again and do not poll status or other tools."
	defaultWaitSeconds = 1800
	waitAll            = "all"
	waitAny            = "any"
)

// startInput is the public first-turn request.
type startInput struct {
	Token       string `json:"orchestrator_token" jsonschema:"Bearer returned by init."`
	Agent       string `json:"subagent"           jsonschema:"Name from list_subagents."`
	Prompt      string `json:"prompt"             jsonschema:"Task for the subagent."`
	CWD         string `json:"cwd"                jsonschema:"Absolute working directory."`
	Description string `json:"description"        jsonschema:"Nonblank task summary shown unchanged in status."`
}

// startOutput identifies the accepted session within its orchestrator.
type startOutput struct {
	ID string `json:"session_id"`
}

// statusInput selects one owned session or all sessions of the bearer.
type statusInput struct {
	Token string `json:"orchestrator_token"   jsonschema:"Bearer returned by init."`
	ID    string `json:"session_id,omitempty" jsonschema:"Session ID returned by start; omit to list owned sessions."`
}

// statusOutput contains owned session summaries, including live faults.
type statusOutput struct {
	Sessions []sessionOutput `json:"sessions"`
}

// sessionOutput exposes status without returning backend identifiers or settings.
type sessionOutput struct {
	ID          string          `json:"session_id"`
	Agent       string          `json:"subagent"`
	Description string          `json:"description"`
	Status      session.Status  `json:"status"`
	Outcome     session.Outcome `json:"outcome,omitempty"`
	failureOutput
}

// waitInput selects a batch and its observation deadline.
type waitInput struct {
	Token string   `json:"orchestrator_token" jsonschema:"Bearer returned by init."`
	IDs   []string `json:"session_ids"        jsonschema:"Session IDs returned by start."`

	Mode string `json:"mode,omitempty" jsonschema:"Return when any or all of the requested subagents finish."`

	//nolint:lll // The SDK reads the exact MCP parameter description from a single struct tag.
	Seconds *float64 `json:"timeout_seconds,omitempty" jsonschema:"Wait limit in seconds (default 1800). Omit unless a specific limit is needed. Timing out does not stop work."`
}

// waitOutput contains the results observable before the wait ended.
type waitOutput struct {
	TimedOut bool         `json:"timed_out,omitempty"`
	Results  []turnOutput `json:"results"`
}

// turnOutput preserves an empty completed response and failures with original details.
type turnOutput struct {
	ID       string          `json:"session_id"`
	Outcome  session.Outcome `json:"outcome"`
	Response *string         `json:"response,omitempty"`
	failureOutput
}

// failureOutput adds classified failure facts without replacing the original message.
type failureOutput struct {
	Error         string `json:"error,omitempty"`
	Code          string `json:"code,omitempty"`
	Uncertain     bool   `json:"uncertain,omitempty"`
	RetryGuidance string `json:"retry_guidance,omitempty"`
}

// registerTurns exposes only operations supported by the current runtime.
func (s *Service) registerTurns() {
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	mcp.AddTool(s.server, &mcp.Tool{Name: toolStart, Description: startDescription}, s.startTurn)
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	mcp.AddTool(s.server, &mcp.Tool{Name: toolStatus, Description: statusDescription}, s.readStatus)
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	mcp.AddTool(s.server, &mcp.Tool{Name: toolWait, Description: waitDescription}, s.waitTurns)
	s.registerControls()
}

// startTurn uses the connection's immutable launch authorization context.
func (s *Service) startTurn(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in startInput,
) (*mcp.CallToolResult, startOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return turnFailure(err), startOutput{}, nil
	}
	defer release()
	bound := ctx.Value(connectionKey{}).(connection)
	depth := uint64(bound.depth) //nolint:gosec // parseDepth accepts only nonnegative decimal integers.
	id, err := s.delegation.Start(
		ctx,
		StartRequest{
			Token:       in.Token,
			Caller:      bound.caller,
			Depth:       depth,
			Agent:       in.Agent,
			CWD:         in.CWD,
			Description: in.Description,
			Prompt:      in.Prompt,
		},
	)
	if err != nil {
		return turnFailure(err), startOutput{}, nil
	}
	return nil, startOutput{ID: id}, nil
}

// readStatus returns only the sessions owned by the supplied credential.
func (s *Service) readStatus(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in statusInput,
) (*mcp.CallToolResult, statusOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return turnFailure(err), statusOutput{}, nil
	}
	defer release()
	views, err := s.delegation.Status(ctx, in.Token, in.ID)
	if err != nil {
		return turnFailure(err), statusOutput{}, nil
	}
	out := statusOutput{Sessions: make([]sessionOutput, 0, len(views))}
	for i := range views {
		view := &views[i]
		out.Sessions = append(
			out.Sessions,
			sessionOutput{
				ID:            view.LocalID,
				Agent:         view.Agent,
				Description:   view.Description,
				Status:        view.Status,
				Outcome:       view.Outcome.OrEmpty(),
				failureOutput: formatFailure(view.Failure.OrEmpty()),
			},
		)
	}
	return nil, out, nil
}

// waitTurns reports progress through MCP without affecting the lifetime of the turn.
func (s *Service) waitTurns(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in waitInput,
) (*mcp.CallToolResult, waitOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return turnFailure(err), waitOutput{}, nil
	}
	defer release()
	cmd, err := in.validate()
	if err != nil {
		return turnFailure(err), waitOutput{}, nil
	}
	result, err := s.delegation.Wait(ctx, cmd, s.notifyWaitProgress(req))
	if err != nil {
		return turnFailure(err), waitOutput{}, nil
	}
	out := waitOutput{TimedOut: result.TimedOut, Results: make([]turnOutput, 0, len(result.Results))}
	for i := range result.Results {
		out.Results = append(out.Results, formatWaitTurn(&result.Results[i]))
	}
	return nil, out, nil
}

// formatWaitTurn maps a settled turn separately from its session summary.
func formatWaitTurn(view *session.View) turnOutput {
	outcome := view.Outcome.OrEmpty()
	if outcome == session.Completed {
		return turnOutput{
			ID:            view.LocalID,
			Outcome:       outcome,
			Response:      view.Response.ToPointer(),
			failureOutput: failureOutput{},
		}
	}
	return turnOutput{
		ID:            view.LocalID,
		Outcome:       outcome,
		Response:      nil,
		failureOutput: formatFailure(view.Failure.OrEmpty()),
	}
}

// validate interprets MCP wait options before converting seconds to a duration.
func (in waitInput) validate() (WaitRequest, error) {
	if len(in.IDs) == 0 {
		return WaitRequest{}, errors.New("session_ids must not be empty")
	}
	for _, id := range in.IDs {
		if strings.TrimSpace(id) == "" {
			return WaitRequest{}, errors.New("session_ids must not contain blank IDs")
		}
	}
	if in.Mode != "" && in.Mode != waitAll && in.Mode != waitAny {
		return WaitRequest{}, errors.New("mode must be all or any")
	}
	seconds := float64(defaultWaitSeconds)
	if in.Seconds != nil {
		seconds = *in.Seconds
	}
	if seconds <= 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
		return WaitRequest{}, errors.New("timeout_seconds must be positive and within the supported duration")
	}
	return WaitRequest{
		Token:    in.Token,
		LocalIDs: in.IDs,
		Any:      in.Mode == waitAny,
		Timeout:  max(time.Nanosecond, time.Duration(seconds*float64(time.Second))),
	}, nil
}

// notifyWaitProgress creates a request-local ordered progress counter only for subscribed callers.
func (*Service) notifyWaitProgress(req *mcp.CallToolRequest) func(context.Context, WaitProgress) {
	progressToken := req.Params.GetProgressToken()
	if progressToken == nil {
		return nil
	}
	var count float64
	return func(ctx context.Context, progress WaitProgress) {
		const message = "%d of %d sessions settled"
		const notifyFailed = "could not deliver wait progress"
		count++
		//nolint:exhaustruct_v5 // The SDK omits total because progress counts updates, not sessions.
		params := &mcp.ProgressNotificationParams{
			ProgressToken: progressToken,
			Progress:      count,
			Message:       fmt.Sprintf(message, progress.Settled, progress.Total),
		}
		if err := req.Session.NotifyProgress(ctx, params); err != nil && ctx.Err() == nil {
			slog.DebugContext(ctx, notifyFailed)
		}
	}
}

// formatFailure maps internal failure facts to an MCP reply.
func formatFailure(f session.FailureError) failureOutput {
	const verifyBeforeRetry = "The prompt may have run. Verify its effects before starting it again."
	var guidance string
	switch {
	case f.Uncertain:
		guidance = verifyBeforeRetry
	case f.MayHaveEffects && f.Code == session.CodePromptHandled:
		const verifyHandledEffects = "Pi handled the input without accepting a managed turn. " +
			"Verify any effects before repeating it."
		guidance = verifyHandledEffects
	case f.MayHaveEffects:
		const verifyEffects = "Verify any effects before repeating the input."
		guidance = verifyEffects
	}
	return failureOutput{Error: f.Message, Code: f.Code, Uncertain: f.Uncertain, RetryGuidance: guidance}
}

// turnFailure preserves full causes while separating tool failure from SDK transport failure.
func turnFailure(err error) *mcp.CallToolResult {
	var result mcp.CallToolResult
	var failure session.FailureError
	_ = errors.As(err, &failure)
	failure.Message = err.Error()
	result.StructuredContent = formatFailure(failure)
	result.SetError(err)
	return &result
}

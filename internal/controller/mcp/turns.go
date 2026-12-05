package mcp

import (
	"context"
	"encoding/json/jsontext"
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
	Description string `json:"description"        jsonschema:"Describe the task in one short sentence."`
}

// startOutput identifies the accepted session within its orchestrator.
type startOutput struct {
	ID string `json:"session_id"`
}

// statusInputSchema distinguishes an omitted session ID from null.
const statusInputSchema = `{
  "type": "object", "additionalProperties": false, "required": ["orchestrator_token"],
  "properties": {
    "orchestrator_token": {"type": "string", "description": "Bearer returned by init."},
    "session_id": {"type": "string", "description": "Session ID returned by start; omit to list owned sessions."}
  }
}`

// statusInput selects one owned session or all sessions of the bearer.
type statusInput struct {
	Token string  `json:"orchestrator_token"`
	ID    *string `json:"session_id,omitempty"`
}

// statusOutput contains owned session summaries.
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
}

// waitInputSchema excludes null for the session list and for optional arguments when present.
//
//nolint:lll // The schema includes the exact MCP parameter descriptions.
const waitInputSchema = `{
  "type": "object", "additionalProperties": false, "required": ["orchestrator_token", "session_ids"],
  "properties": {
    "orchestrator_token": {"type": "string", "description": "Bearer returned by init."},
    "session_ids": {"type": "array", "items": {"type": "string"}, "description": "Session IDs returned by start."},
    "mode": {"type": "string", "description": "Return when any or all of the requested subagents finish."},
    "timeout_seconds": {"type": "number", "description": "Wait limit in seconds (default 1800). Omit unless a specific limit is needed. Timing out does not stop work."}
  }
}`

// waitInput selects a batch and its observation deadline.
type waitInput struct {
	Token   string   `json:"orchestrator_token"`
	IDs     []string `json:"session_ids"`
	Mode    *string  `json:"mode,omitempty"`
	Seconds *float64 `json:"timeout_seconds,omitempty"`
}

// waitOutput contains the results observable before the wait ended.
type waitOutput struct {
	TimedOut bool         `json:"timed_out,omitempty"`
	Results  []turnOutput `json:"results"`
}

// turnOutput includes the unmodified answer only for completed tasks, even when it is empty.
type turnOutput struct {
	ID       string          `json:"session_id"`
	Outcome  session.Outcome `json:"outcome"`
	Response *string         `json:"response,omitempty"`
}

// registerTurns exposes only operations supported by the current runtime.
func (s *Service) registerTurns() {
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	addTool(s, &mcp.Tool{Name: toolStart, Description: startDescription}, s.startTurn)
	//nolint:exhaustruct_v5 // The SDK derives the output schema and defaults optional tool metadata.
	addTool(
		s,
		&mcp.Tool{Name: toolStatus, Description: statusDescription, InputSchema: jsontext.Value(statusInputSchema)},
		s.readStatus,
	)
	//nolint:exhaustruct_v5 // The SDK derives the output schema and defaults optional tool metadata.
	addTool(
		s,
		&mcp.Tool{Name: toolWait, Description: waitDescription, InputSchema: jsontext.Value(waitInputSchema)},
		s.waitTurns,
	)
	s.registerControls()
}

// startTurn uses the connection's immutable launch authorization context.
func (s *Service) startTurn(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in startInput,
) (startOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return startOutput{}, err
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
	return startOutput{ID: id}, err
}

// readStatus returns only the sessions owned by the supplied credential.
func (s *Service) readStatus(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in statusInput,
) (statusOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return statusOutput{}, err
	}
	defer release()
	var id string
	if in.ID != nil {
		id = *in.ID
		if strings.TrimSpace(id) == "" {
			const blankID invalidToolArgumentError = "session_id must not be blank; omit it to list owned sessions"
			return statusOutput{}, blankID
		}
	}
	views, err := s.delegation.Status(ctx, in.Token, id)
	if err != nil {
		return statusOutput{}, err
	}
	out := statusOutput{Sessions: make([]sessionOutput, 0, len(views))}
	for i := range views {
		view := &views[i]
		out.Sessions = append(
			out.Sessions,
			sessionOutput{
				ID:          view.LocalID,
				Agent:       view.Agent,
				Description: view.Description,
				Status:      view.Status,
				Outcome:     view.Outcome.OrEmpty(),
			},
		)
	}
	return out, nil
}

// waitTurns reports progress through MCP without affecting the lifetime of the turn.
func (s *Service) waitTurns(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in waitInput,
) (waitOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return waitOutput{}, err
	}
	defer release()
	cmd, err := in.validate()
	if err != nil {
		return waitOutput{}, err
	}
	result, err := s.delegation.Wait(ctx, cmd, s.notifyWaitProgress(req))
	if err != nil {
		return waitOutput{}, err
	}
	out := waitOutput{
		TimedOut: result.TimedOut,
		Results:  make([]turnOutput, 0, len(result.Results)),
	}
	for i := range result.Results {
		out.Results = append(out.Results, formatWaitTurn(&result.Results[i]))
	}
	return out, nil
}

// formatWaitTurn maps a settled turn separately from its session summary.
func formatWaitTurn(view *session.View) turnOutput {
	outcome := view.Outcome.OrEmpty()
	var response *string
	if outcome == session.Completed {
		response = view.Response.ToPointer()
	}
	return turnOutput{
		ID:       view.LocalID,
		Outcome:  outcome,
		Response: response,
	}
}

// validate interprets MCP wait options before converting seconds to a duration.
func (in waitInput) validate() (WaitRequest, error) {
	const (
		emptyIDs    invalidToolArgumentError = "session_ids must not be empty"
		blankID     invalidToolArgumentError = "session_ids must not contain blank IDs"
		invalidMode invalidToolArgumentError = "mode must be all or any"
		badTimeout  invalidToolArgumentError = "timeout_seconds must be positive and within the supported duration"
	)
	if len(in.IDs) == 0 {
		return WaitRequest{}, emptyIDs
	}
	for _, id := range in.IDs {
		if strings.TrimSpace(id) == "" {
			return WaitRequest{}, blankID
		}
	}
	mode := waitAll
	if in.Mode != nil {
		mode = *in.Mode
	}
	if mode != waitAll && mode != waitAny {
		return WaitRequest{}, invalidMode
	}
	seconds := float64(defaultWaitSeconds)
	if in.Seconds != nil {
		seconds = *in.Seconds
	}
	if seconds <= 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
		return WaitRequest{}, badTimeout
	}
	return WaitRequest{
		Token:    in.Token,
		LocalIDs: in.IDs,
		Any:      mode == waitAny,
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

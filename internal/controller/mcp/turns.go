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

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	// toolStart submits the first turn.
	toolStart = "subagent_start"
	// toolStatus reads owner-scoped session state.
	toolStatus = "subagent_status"
	// toolWait observes owner-scoped results.
	toolWait = "subagent_wait"
	// startDescription summarizes subagent_start behavior and lost-response recovery.
	startDescription = "Start a subagent on a task in the background and return its session_id. " +
		"If this call's response is lost, call subagent_status without session_id before retrying " +
		"to avoid duplicate sessions."
	// statusDescription clarifies that subagent_status returns metadata rather than responses.
	statusDescription = "Show summary status and outcome for one session or all your sessions. " +
		"Does not return subagent responses; use subagent_wait to wait for and read results."
	// waitDescription explains subagent_wait modes, stop handling, and retry guidance.
	waitDescription = "Wait for results from one or more subagents. " +
		"Do not retry work with stopped_by=user unless the operator asks. " +
		"Already-finished sessions return immediately, so after a timeout or a mode=any return, " +
		"pass only the remaining session_ids. Do not poll subagent_status or other tools."
	// defaultWaitSeconds is the default wait timeout when timeout_seconds is omitted.
	defaultWaitSeconds = 1800
	// waitAll waits for every requested session to settle.
	waitAll = "all"
	// waitAny returns as soon as at least one requested session settles.
	waitAny = "any"
)

// startInput is the public first-turn request.
type startInput struct {
	discoveryInput
	// Agent names the subagent role to start.
	Agent string `json:"subagent" jsonschema:"Name of an available subagent."`
	// Prompt is the initial task sent to the subagent.
	Prompt string `json:"prompt" jsonschema:"Task for the subagent."`
	// CWD is the absolute directory in which the subagent works.
	CWD string `json:"cwd" jsonschema:"Absolute path to an existing directory where the subagent should work."`
	// Description is the short task summary displayed in subagent_status.
	//nolint:lll // Struct tags carry the exact MCP parameter descriptions.
	Description string `json:"description" jsonschema:"Short task summary shown in subagent_status (not sent to the subagent)."`
}

// startOutput identifies the accepted session within its orchestrator.
type startOutput struct {
	// ID is the caller-scoped identifier of the started session.
	ID string `json:"session_id"`
}

// statusInputSchema distinguishes an omitted session ID from null.
//
//nolint:lll // The schema includes the exact MCP parameter descriptions.
const statusInputSchema = `{
  "type": "object", "additionalProperties": false, "required": ["orchestrator_token"],
  "properties": {
    "orchestrator_token": {"type": "string", "description": "Orchestrator token from init or session context."},
    "session_id": {"type": "string", "description": "ID of a subagent session under this orchestrator_token; omit to list all your sessions."}
  }
}`

// statusInput selects one owned session or all sessions of the bearer.
type statusInput struct {
	discoveryInput
	// ID optionally selects a single session; nil lists all owned sessions.
	ID *string `json:"session_id,omitempty"`
}

// statusOutput contains owned session summaries.
type statusOutput struct {
	// Sessions holds the caller-visible status summaries.
	Sessions []sessionOutput `json:"sessions"`
}

// sessionOutput exposes status without returning backend identifiers or settings.
type sessionOutput struct {
	// ID is the caller-scoped session identifier.
	ID string `json:"session_id"`
	// Agent names the configured subagent role.
	Agent string `json:"subagent"`
	// Description is the task summary supplied at start.
	Description string `json:"description"`
	// Status is the current execution state.
	Status execution.Status `json:"status"`
	// StoppedBy identifies who stopped the session when stopped.
	StoppedBy string `json:"stopped_by,omitempty"`
	// Outcome records the settled result when available.
	Outcome execution.Outcome `json:"outcome,omitempty"`
}

// waitInputSchema excludes null for the session list and for optional arguments when present.
//
//nolint:lll // The schema includes the exact MCP parameter descriptions.
const waitInputSchema = `{
  "type": "object", "additionalProperties": false, "required": ["orchestrator_token", "session_ids"],
  "properties": {
    "orchestrator_token": {"type": "string", "description": "Orchestrator token from init or session context."},
    "session_ids": {"type": "array", "minItems": 1, "items": {"type": "string"}, "description": "One or more subagent session IDs under this orchestrator_token."},
    "mode": {"type": "string", "enum": ["all", "any"], "default": "all", "description": "all (default): wait until every requested session finishes; any: return as soon as at least one is finished (may return multiple finished results)."},
    "timeout_seconds": {"type": "number", "default": 1800, "exclusiveMinimum": 0, "description": "Positive wait limit in seconds (default 1800). Omit unless you need a different limit. A timeout does not stop work."}
  }
}`

// waitInput selects a batch and its observation deadline.
type waitInput struct {
	discoveryInput
	// IDs lists the caller-scoped session identifiers to wait on.
	IDs []string `json:"session_ids"`
	// Mode optionally selects "all" or "any".
	Mode *string `json:"mode,omitempty"`
	// Seconds optionally overrides the default wait timeout.
	Seconds *float64 `json:"timeout_seconds,omitempty"`
}

// waitOutput contains the results observable before the wait ended.
type waitOutput struct {
	// TimedOut reports whether waiting stopped at the deadline.
	TimedOut bool `json:"timed_out,omitempty"`
	// Results holds the finished session outputs observed so far.
	Results []turnOutput `json:"results"`
}

// turnOutput includes the unmodified answer only for completed tasks, even when it is empty.
type turnOutput struct {
	// ID is the caller-scoped session identifier.
	ID string `json:"session_id"`
	// StoppedBy identifies who stopped the turn when applicable.
	StoppedBy string `json:"stopped_by,omitempty"`
	// Outcome is the settled execution outcome.
	Outcome execution.Outcome `json:"outcome"`
	// Response carries the subagent reply for completed turns.
	Response *string `json:"response,omitempty"`
}

// registerTurns exposes only operations supported by the current runtime.
func (s *Service) registerTurns() {
	//nolint:exhaustruct_v5 // Registration supplies the input schema; the SDK defaults output and metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolStart,
			Description: startDescription,
			Annotations: writeAnnotations(true, false, true),
		},
		s.startTurn,
	)
	//nolint:exhaustruct_v5 // The SDK derives the output schema and defaults optional tool metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolStatus,
			Description: statusDescription,
			InputSchema: jsontext.Value(statusInputSchema),
			Annotations: readOnlyAnnotations(),
		},
		s.readStatus,
	)
	//nolint:exhaustruct_v5 // The SDK derives the output schema and defaults optional tool metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolWait,
			Description: waitDescription,
			InputSchema: jsontext.Value(waitInputSchema),
			Annotations: readOnlyAnnotations(),
		},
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
	id, err := s.usecase.StartSubagent(
		ctx,
		in.credentials(ctx),
		StartRequest{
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
	views, err := s.usecase.SubagentStatus(ctx, in.credentials(ctx), id)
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
				StoppedBy:   view.StoppedBy.OrEmpty(),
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
	result, err := s.usecase.WaitSubagents(ctx, in.credentials(ctx), cmd, s.notifyWaitProgress(req))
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
func formatWaitTurn(view *delegation.View) turnOutput {
	return turnOutput{
		ID:        view.LocalID,
		Outcome:   view.Outcome.OrEmpty(),
		StoppedBy: view.StoppedBy.OrEmpty(),
		Response:  view.WaitResponse().ToPointer(),
	}
}

// validate interprets MCP wait options before converting seconds to a duration.
func (in waitInput) validate() (WaitRequest, error) {
	const (
		emptyIDs    invalidToolArgumentError = "session_ids must not be empty"
		blankID     invalidToolArgumentError = "session_ids must not contain blank IDs"
		invalidMode invalidToolArgumentError = "mode must be all or any"
		badTimeout  invalidToolArgumentError = "timeout_seconds is out of range. " +
			"Use a positive number of seconds or omit it for the 1800-second default."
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

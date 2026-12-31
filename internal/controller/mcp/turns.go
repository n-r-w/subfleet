package mcp

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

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
	// startDescription summarizes subagent_start behavior, cross-session temp paths, and uncertain-result recovery.
	startDescription = "Start a subagent on a task in the background and return its session_id. " +
		"When asking the subagent to write temporary files outside cwd, " +
		"pass paths under the system temporary directory rather than a backend session or artifact directory " +
		"(which other sessions or sandboxed backends cannot write to). " +
		"If the result is uncertain, call subagent_status without session_id before retrying " +
		"to avoid duplicate sessions."
	// statusDescription clarifies that subagent_status returns metadata rather than responses.
	statusDescription = "Show summary status and outcome for one session or all your sessions. " +
		"Does not return subagent responses; use subagent_wait to wait for and read results."
	// waitDescription explains incremental delivery and how to continue waiting.
	waitDescription = "Wait until at least one requested active session settles, " +
		"then return all available results once; " +
		"inactive sessions return immediately without blocking. " +
		"Continue waiting with subagent_wait for sessions still running instead of polling subagent_status. " +
		"Retry work stopped by the user only if the user asks."
	// waitTimeoutProperty is the duration argument advertised per caller.
	waitTimeoutProperty = "timeout_seconds"
	// waitInactiveNotice explains why inactive targets will not return another result.
	waitInactiveNotice = "Inactive sessions have no running task and no unread result; no response will arrive."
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
	// Description is the human-readable task title shown to the user and in subagent_status.
	//nolint:lll // Struct tags carry the exact MCP parameter descriptions.
	Description string `json:"description" jsonschema:"Concise human-readable task title shown to the user and in subagent_status (not sent to the subagent). Describe the work in a short phrase rather than a single-word label."`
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
    "timeout_seconds": {"type": "number", "exclusiveMinimum": 0}
  }
}`

// projectWaitSchema replaces the wait tool in the caller's filtered inventory, including continuation grants.
func projectWaitSchema(tools []*mcp.Tool, policy delegation.WaitPolicy) {
	for i, tool := range tools {
		if tool.Name == toolWait {
			tools[i] = advertiseWaitPolicy(tool, policy)
			return
		}
	}
}

// advertiseWaitPolicy copies the registered tool and annotates the discovery schema only.
func advertiseWaitPolicy(tool *mcp.Tool, policy delegation.WaitPolicy) *mcp.Tool {
	const (
		bounded   = "Positive wait limit in seconds (default %g, max %g)."
		unbounded = "Positive wait limit in seconds (default %g)."
		guidance  = " Omit unless you need a different limit. A timeout does not stop work."
	)
	// Registration normalizes the static input into a typed schema. Keep its validation unchanged.
	registered := tool.InputSchema.(*jsonschema.Schema)
	schema := *registered
	schema.Properties = maps.Clone(registered.Properties)
	timeout := *registered.Properties[waitTimeoutProperty]
	def := policy.Default().Seconds()
	const secondsBitSize = 64
	timeout.Default = strconv.AppendFloat(nil, def, 'f', -1, secondsBitSize)
	timeout.Description = fmt.Sprintf(unbounded, def) + guidance
	if ceiling, ok := policy.Max().Get(); ok {
		seconds := ceiling.Seconds()
		timeout.Maximum = &seconds
		timeout.Description = fmt.Sprintf(bounded, def, seconds) + guidance
	}
	schema.Properties[waitTimeoutProperty] = &timeout
	listed := *tool
	listed.InputSchema = &schema
	return &listed
}

// waitInput selects a batch and its observation deadline.
type waitInput struct {
	discoveryInput
	// IDs lists the caller-scoped session identifiers to wait on.
	IDs []string `json:"session_ids"`
	// Seconds optionally overrides the default wait timeout.
	Seconds *float64 `json:"timeout_seconds,omitempty"`
}

// validate interprets MCP wait options before converting seconds to a duration.
func (in waitInput) validate() (WaitRequest, error) {
	const (
		emptyIDs   invalidToolArgumentError = "session_ids must not be empty"
		blankID    invalidToolArgumentError = "session_ids must not contain blank IDs"
		badTimeout invalidToolArgumentError = "timeout_seconds is out of range. " +
			"Use a representable positive number of seconds or omit it for the default."
	)
	if len(in.IDs) == 0 {
		return WaitRequest{}, emptyIDs
	}
	for _, id := range in.IDs {
		if strings.TrimSpace(id) == "" {
			return WaitRequest{}, blankID
		}
	}
	var timeout mo.Option[time.Duration]
	if in.Seconds != nil {
		seconds := *in.Seconds
		// Rounding up keeps positive sub-nanosecond requests positive and avoids truncating at a ceiling.
		nanos := math.Ceil(seconds * float64(time.Second))
		if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || nanos >= float64(math.MaxInt64) {
			return WaitRequest{}, badTimeout
		}
		timeout = mo.Some(time.Duration(nanos))
	}
	return WaitRequest{
		LocalIDs: in.IDs,
		Timeout:  timeout,
	}, nil
}

// waitOutput contains the results observable before the wait ended.
type waitOutput struct {
	// TimedOut reports whether waiting stopped at the deadline.
	TimedOut bool `json:"timed_out,omitempty"`
	// Results holds the finished session outputs observed so far.
	Results []turnOutput `json:"results"`
	// InactiveSessionIDs lists targets that have no running task or unread outcome.
	InactiveSessionIDs []string `json:"inactive_session_ids,omitempty"`
	// Notice explains the inactive state when any target is inactive.
	Notice string `json:"notice,omitempty"`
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
		TimedOut:           result.TimedOut,
		Results:            make([]turnOutput, 0, len(result.Results)),
		InactiveSessionIDs: result.InactiveLocalIDs,
		Notice:             "",
	}
	if len(out.InactiveSessionIDs) != 0 {
		out.Notice = waitInactiveNotice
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

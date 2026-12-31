package execution

import (
	"database/sql"
	"encoding/json/v2"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

const (
	emptyPayload = `{}` // emptyPayload represents an event with no additional facts.
)

// eventRecord holds the optional facts of one normalized history event.
type eventRecord struct {
	// StoppedBy identifies the actor or mechanism that terminated the turn or session.
	StoppedBy *string `json:"stopped_by,omitempty"`
	// BackendID stores the backend-native session identifier when bound or accepted.
	BackendID string `json:"backend_session_id,omitempty"`
	// Prompt stores the submitted user or turn prompt text.
	Prompt string `json:"prompt,omitempty"`
	// Kind classifies an assistant or tool output event.
	Kind execution.OutputKind `json:"kind,omitempty"`
	// Text stores output or status message content.
	Text string `json:"text,omitempty"`
	// Tool stores the invoked tool name.
	Tool string `json:"tool,omitempty"`
	// ToolServer stores the canonical MCP server when known.
	ToolServer string `json:"tool_server,omitempty"`
	// ToolOutput stores normalized payload text separately from raw Text.
	ToolOutput string `json:"tool_output,omitempty"`
	// ToolID stores the backend call identifier for a tool event.
	ToolID string `json:"tool_id,omitempty"`
	// ToolSubject stores the human-readable target summary of a tool call.
	ToolSubject string `json:"tool_subject,omitempty"`
	// ToolArgs stores decoded JSON arguments passed to the tool.
	ToolArgs map[string]any `json:"tool_args,omitzero"`
	// NestedTools retains native child observations.
	NestedTools execution.NestedTools `json:"nested_tools,omitempty"`
	// Background marks a running invocation that moved to the background.
	Background bool `json:"background,omitempty,omitzero"`
	// Failed reports whether the event or tool call ended in error.
	Failed bool `json:"is_error,omitempty"`
	// Outcome records the terminal outcome of a turn or session.
	Outcome execution.Outcome `json:"outcome,omitempty"`
	// Response stores the final assistant response captured on completion.
	Response *string `json:"response,omitempty"`
	// Failure stores structured diagnostic details for a failed event.
	Failure *viewrow.Failure `json:"failure,omitempty"`
	// Detail stores auxiliary diagnostic or state-transition context.
	Detail string `json:"detail,omitempty"`
	// PaneScreen stores a captured terminal screen snapshot when available.
	PaneScreen string `json:"pane_screen,omitempty"`
	// HandlerID identifies the driver handler that executed the session.
	HandlerID string `json:"handler_id,omitempty"`
	// InstalledVersion records the detected backend CLI version.
	InstalledVersion string `json:"installed_version,omitempty"`
}

// encodeEvent stores only the facts of the event, not the whole session view.
func encodeEvent(update executionuc.TurnUpdate) (string, error) {
	var row eventRecord
	row.PaneScreen = update.PaneScreen
	if update.Detail != nil {
		row.Detail = update.Detail.Error()
	}
	switch update.Event {
	case execution.BackendBound:
		row.BackendID = update.BackendID
	case execution.TurnAccepted, execution.TurnSteered, execution.InputQueued:
		row.Prompt = update.Prompt
		row.BackendID = update.BackendID
	case execution.Output:
		row.Kind = update.Progress.Kind
		row.Text = update.Progress.Text
		row.Tool = update.Progress.Tool
		row.ToolServer = update.Progress.ToolServer
		row.ToolOutput = update.Progress.ToolOutput
		row.ToolID = update.Progress.ToolID
		row.ToolSubject = update.Progress.Subject
		row.ToolArgs = update.Progress.Args
		row.Failed = update.Progress.Failed
		row.NestedTools = update.Progress.NestedTools
		row.Background = update.Progress.Background
	case execution.TurnFinished, execution.SteeringFailed:
		row.Outcome = update.View.Outcome.OrEmpty()
		row.StoppedBy = update.View.StoppedBy.ToPointer()
		row.Response = update.View.Response.ToPointer()
		if failure, ok := update.View.Failure.Get(); ok {
			record := viewrow.NewFailure(failure)
			row.Failure = &record
		}
	case execution.LaunchBound:
		row.HandlerID = update.Binding.HandlerID
		row.InstalledVersion = update.Binding.InstalledVersion
	case execution.ObservationLost,
		execution.ProcessExited,
		execution.SessionSuspended,
		execution.RuntimeReleased,
		execution.RuntimeReleaseFailed,
		execution.RuntimeCleanupBlocked:
		// Only the common details apply.
	case execution.SubmissionFailed:
		if update.View.CandidateStop.IsSome() {
			row.StoppedBy = update.View.CandidateStop.ToPointer()
			row.Outcome = execution.Stopped
		}
		if failure, ok := update.SubmissionFailure.Get(); ok {
			record := viewrow.NewFailure(failure)
			row.Failure = &record
		}
	case execution.WorkflowEvent,
		execution.OrdinaryPosted,
		execution.SteerAdmitted,
		execution.SteerPosted,
		execution.OutgoingChange:
		return "", fmt.Errorf("%s is not a delegated execution update", update.Event)
	case execution.SessionCreated,
		execution.InputSent,
		execution.InterruptIntent,
		execution.RuntimeBound,
		execution.CheckpointSaved:
		return emptyPayload, nil
	}
	body, err := json.Marshal(row)
	return string(body), err
}

// encodeFailure stores nullable failure facts without losing the original text.
func encodeFailure(value mo.Option[execution.FailureError]) (sql.NullString, error) {
	failure, ok := value.Get()
	if !ok {
		return sql.NullString{}, nil
	}
	body, err := json.Marshal(viewrow.NewFailure(failure))
	if err != nil {
		return sql.NullString{}, fmt.Errorf("encode turn failure: %w", err)
	}
	return sql.NullString{
		String: string(body),
		Valid:  true,
	}, nil
}

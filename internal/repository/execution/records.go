package execution

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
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
	StoppedBy        *string              `json:"stopped_by,omitempty"`
	BackendID        string               `json:"backend_session_id,omitempty"`
	Prompt           string               `json:"prompt,omitempty"`
	Kind             execution.OutputKind `json:"kind,omitempty"`
	Text             string               `json:"text,omitempty"`
	Tool             string               `json:"tool,omitempty"`
	ToolID           string               `json:"tool_id,omitempty"`
	ToolSubject      string               `json:"tool_subject,omitempty"`
	ToolArgs         map[string]any       `json:"tool_args,omitzero"`
	Failed           bool                 `json:"is_error,omitempty"`
	Outcome          execution.Outcome    `json:"outcome,omitempty"`
	Response         *string              `json:"response,omitempty"`
	Failure          *viewrow.Failure     `json:"failure,omitempty"`
	Detail           string               `json:"detail,omitempty"`
	PaneScreen       string               `json:"pane_screen,omitempty"`
	HandlerID        string               `json:"handler_id,omitempty"`
	InstalledVersion string               `json:"installed_version,omitempty"`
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
		row.ToolID = update.Progress.ToolID
		row.ToolSubject = update.Progress.Subject
		row.ToolArgs = update.Progress.Args
		row.Failed = update.Progress.Failed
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
	case execution.WorkflowEvent:
		return "", errors.New("workflow events are not execution updates")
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

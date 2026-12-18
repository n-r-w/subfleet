package session

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

const (
	// viewColumns projects the session summary and current turn result.
	viewColumns = `s.id,s.local_session_id,s.agent,s.description,s.status,s.execution_revision,s.last_event_seq,
 s.runtime_json IS NOT NULL,
 s.outcome,r.response,coalesce(r.failure_json,s.last_failure_json)`
	// currentResult joins the result for the current prompt, if any.
	currentResult = ` FROM sessions s LEFT JOIN turn_results r ON r.session_id=s.id AND r.prompt_number=s.prompt_number `
	// selectOwned reads only sessions owned by the authenticated orchestrator.
	selectOwned = `SELECT ` + viewColumns + currentResult +
		`WHERE s.orchestrator_id=? AND (?='' OR s.local_session_id=?) ORDER BY s.created_at_ms,s.rowid`
	emptyPayload = `{}` // emptyPayload represents an event with no additional facts.
)

// failureRecord is the stable JSON form of failure facts.
type failureRecord struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	Uncertain      bool   `json:"uncertain"`
	MayHaveEffects bool   `json:"may_have_effects,omitempty"`
}

// newFailureRecord captures the original diagnostic at the serialization boundary.
func newFailureRecord(failure state.FailureError) failureRecord {
	return failureRecord{
		Code:           failure.Code,
		Message:        failure.Error(),
		Uncertain:      failure.Uncertain,
		MayHaveEffects: failure.MayHaveEffects,
	}
}

// workflowStageRecord is the stable JSON form of a workflow stage reference in session history.
type workflowStageRecord struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
}

// workflowEventRecord is the stable JSON form of a workflow lifecycle event in session history.
type workflowEventRecord struct {
	RunID             string               `json:"run_id"`
	WorkflowID        string               `json:"workflow_id"`
	Revision          int64                `json:"revision"`
	Kind              workflow.EventKind   `json:"kind"`
	From              *workflowStageRecord `json:"from,omitempty"`
	To                *workflowStageRecord `json:"to,omitempty"`
	Ground            *string              `json:"ground,omitempty"`
	Basis             *string              `json:"basis,omitempty"`
	Reason            *string              `json:"reason,omitempty"`
	SuccessorID       *string              `json:"successor_id,omitempty"`
	SuccessorWorkflow *string              `json:"successor_workflow_id,omitempty"`
	SuccessorStage    *workflowStageRecord `json:"successor_stage,omitempty"`
	CreatedAt         time.Time            `json:"created_at"`
}

func newWorkflowStageRecord(stage mo.Option[workflow.StageRef]) *workflowStageRecord {
	ref, ok := stage.Get()
	if !ok {
		return nil
	}
	return &workflowStageRecord{
		ID:      ref.ID,
		Summary: ref.Summary,
	}
}

func newWorkflowEventRecord(event workflow.Event) *workflowEventRecord {
	return &workflowEventRecord{
		RunID:             event.RunID,
		WorkflowID:        event.WorkflowID,
		Revision:          event.Revision,
		Kind:              event.Kind,
		From:              newWorkflowStageRecord(event.From),
		To:                newWorkflowStageRecord(event.To),
		Ground:            event.Ground.ToPointer(),
		Basis:             event.Basis.ToPointer(),
		Reason:            event.Reason.ToPointer(),
		SuccessorID:       event.SuccessorID.ToPointer(),
		SuccessorWorkflow: event.SuccessorWorkflow.ToPointer(),
		SuccessorStage:    newWorkflowStageRecord(event.SuccessorStage),
		CreatedAt:         event.CreatedAt,
	}
}

func encodeWorkflowEventPayload(event workflow.Event) (string, error) {
	body, err := json.Marshal(eventRecord{
		BackendID:        "",
		Prompt:           "",
		Kind:             "",
		Text:             "",
		Tool:             "",
		ToolID:           "",
		ToolSubject:      "",
		ToolArgs:         nil,
		Failed:           false,
		Outcome:          "",
		Response:         nil,
		Failure:          nil,
		Detail:           "",
		PaneScreen:       "",
		HandlerID:        "",
		InstalledVersion: "",
		Workflow:         newWorkflowEventRecord(event),
	})
	return string(body), err
}

// eventRecord holds the optional facts of one normalized history event.
type eventRecord struct {
	BackendID        string               `json:"backend_session_id,omitempty"`
	Prompt           string               `json:"prompt,omitempty"`
	Kind             state.OutputKind     `json:"kind,omitempty"`
	Text             string               `json:"text,omitempty"`
	Tool             string               `json:"tool,omitempty"`
	ToolID           string               `json:"tool_id,omitempty"`
	ToolSubject      string               `json:"tool_subject,omitempty"`
	ToolArgs         map[string]any       `json:"tool_args,omitzero"`
	Failed           bool                 `json:"is_error,omitempty"`
	Outcome          state.Outcome        `json:"outcome,omitempty"`
	Response         *string              `json:"response,omitempty"`
	Failure          *failureRecord       `json:"failure,omitempty"`
	Detail           string               `json:"detail,omitempty"`
	PaneScreen       string               `json:"pane_screen,omitempty"`
	HandlerID        string               `json:"handler_id,omitempty"`
	InstalledVersion string               `json:"installed_version,omitempty"`
	Workflow         *workflowEventRecord `json:"workflow,omitempty"`
}

// encodeEvent stores only the facts of the event, not the whole session view.
func encodeEvent(update session.TurnUpdate) (string, error) {
	var row eventRecord
	row.PaneScreen = update.PaneScreen
	if update.Detail != nil {
		row.Detail = update.Detail.Error()
	}
	switch update.Event {
	case state.BackendBound:
		row.BackendID = update.BackendID
	case state.TurnAccepted, state.TurnSteered, state.InputQueued:
		row.Prompt = update.Prompt
		row.BackendID = update.BackendID
	case state.Output:
		row.Kind = update.Progress.Kind
		row.Text = update.Progress.Text
		row.Tool = update.Progress.Tool
		row.ToolID = update.Progress.ToolID
		row.ToolSubject = update.Progress.Subject
		row.ToolArgs = update.Progress.Args
		row.Failed = update.Progress.Failed
	case state.TurnFinished, state.SteeringFailed:
		row.Outcome = update.View.Outcome.OrEmpty()
		row.Response = update.View.Response.ToPointer()
		if failure, ok := update.View.Failure.Get(); ok {
			record := newFailureRecord(failure)
			row.Failure = &record
		}
	case state.LaunchBound:
		row.HandlerID = update.Binding.HandlerID
		row.InstalledVersion = update.Binding.InstalledVersion
	case state.ObservationLost,
		state.ProcessExited,
		state.SessionSuspended,
		state.RuntimeReleased,
		state.RuntimeReleaseFailed,
		state.RuntimeCleanupBlocked:
		// Only the common details apply.
	case state.SubmissionFailed:
		if failure, ok := update.SubmissionFailure.Get(); ok {
			record := newFailureRecord(failure)
			row.Failure = &record
		}
	case state.WorkflowEvent:
		return "", errors.New("workflow events are not execution updates")
	case state.SessionCreated, state.InputSent, state.InterruptIntent, state.RuntimeBound, state.CheckpointSaved:
		return emptyPayload, nil
	}
	body, err := json.Marshal(row)
	return string(body), err
}

// encodeFailure stores nullable failure facts without losing the original text.
func encodeFailure(value mo.Option[state.FailureError]) (sql.NullString, error) {
	failure, ok := value.Get()
	if !ok {
		return sql.NullString{}, nil
	}
	body, err := json.Marshal(newFailureRecord(failure))
	if err != nil {
		return sql.NullString{}, fmt.Errorf("encode turn failure: %w", err)
	}
	return sql.NullString{
		String: string(body),
		Valid:  true,
	}, nil
}

// ReadSessions selects one owner's summaries in one read snapshot.
func (s *Service) ReadSessions(ctx context.Context, owner, localID string) (_ []state.View, err error) {
	rows, err := s.db.Reader.QueryContext(ctx, selectOwned, owner, localID, localID)
	if err != nil {
		return nil, fmt.Errorf("query owned sessions: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close owned session rows: %w", closeErr))
		}
	}()
	views := make([]state.View, 0)
	for rows.Next() {
		view, scanErr := scanView(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("read owned session: %w", scanErr)
		}
		views = append(views, view)
	}
	if readErr := rows.Err(); readErr != nil {
		return nil, fmt.Errorf("read owned sessions: %w", readErr)
	}
	return views, nil
}

// scanView decodes the common session view and any fields that the same query includes.
func scanView(rows *sql.Rows, extra ...any) (state.View, error) {
	var view state.View
	var outcome, response, failure sql.NullString
	const viewColumnCount = 11
	columns := make([]any, 0, viewColumnCount+len(extra))
	columns = append(columns,
		&view.ID, &view.LocalID, &view.Agent, &view.Description, &view.Status,
		&view.Revision, &view.LastSeq, &view.HasRuntime,
		&outcome, &response, &failure,
	)
	if err := rows.Scan(append(columns, extra...)...); err != nil {
		return state.View{}, err
	}
	view.Outcome = mo.TupleToOption(state.Outcome(outcome.String), outcome.Valid)
	view.Response = mo.TupleToOption(response.String, response.Valid)
	if failure.Valid {
		var record failureRecord
		if err := json.Unmarshal([]byte(failure.String), &record); err != nil {
			return state.View{}, fmt.Errorf("decode session %s failure: %w", view.ID, err)
		}
		view.Failure = mo.Some(state.FailureError{
			Code:           record.Code,
			Cause:          errors.New(record.Message),
			Uncertain:      record.Uncertain,
			MayHaveEffects: record.MayHaveEffects,
		})
	}
	return view, nil
}

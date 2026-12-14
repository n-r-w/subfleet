package session

import (
	"encoding/json/v2"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/utils/jsonopts"
)

// savedHistoryRecord reads optional members without changing the existing event writer's omission rules.
type savedHistoryRecord struct {
	BackendID        *string              `json:"backend_session_id"`
	Prompt           *string              `json:"prompt"`
	Kind             *state.OutputKind    `json:"kind"`
	Text             *string              `json:"text"`
	Tool             *string              `json:"tool"`
	ToolID           *string              `json:"tool_id"`
	ToolSubject      *string              `json:"tool_subject"`
	ToolArgs         map[string]any       `json:"tool_args"`
	Failed           *bool                `json:"is_error"`
	Outcome          *state.Outcome       `json:"outcome"`
	Response         *string              `json:"response"`
	Failure          *savedHistoryFailure `json:"failure"`
	Detail           *string              `json:"detail"`
	PaneScreen       *string              `json:"pane_screen"`
	HandlerID        *string              `json:"handler_id"`
	InstalledVersion *string              `json:"installed_version"`
	Workflow         *workflowEventRecord `json:"workflow"`
}

// savedHistoryFailure reads the original diagnostic and retains the presence of its optional classification.
type savedHistoryFailure struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	Uncertain      bool   `json:"uncertain"`
	MayHaveEffects *bool  `json:"may_have_effects"`
}

// decodeHistoryFacts converts the persisted representation to neutral values for inspection.
func decodeHistoryFacts(data []byte) (state.HistoryFacts, error) {
	var record savedHistoryRecord
	if err := json.Unmarshal(data, &record, jsonopts.PreserveNumbers()); err != nil {
		return state.HistoryFacts{}, err
	}
	var failure mo.Option[state.HistoryFailure]
	if saved := record.Failure; saved != nil {
		failure = mo.Some(state.HistoryFailure{
			Code:           saved.Code,
			Message:        saved.Message,
			Uncertain:      saved.Uncertain,
			MayHaveEffects: mo.PointerToOption(saved.MayHaveEffects),
		})
	}
	var wf mo.Option[workflow.Event]
	if saved := record.Workflow; saved != nil {
		wf = mo.Some(workflow.Event{
			RunID:             saved.RunID,
			WorkflowID:        saved.WorkflowID,
			Revision:          saved.Revision,
			Kind:              saved.Kind,
			From:              decodeWorkflowStage(saved.From),
			To:                decodeWorkflowStage(saved.To),
			Ground:            mo.PointerToOption(saved.Ground),
			Basis:             mo.PointerToOption(saved.Basis),
			Reason:            mo.PointerToOption(saved.Reason),
			SuccessorID:       mo.PointerToOption(saved.SuccessorID),
			SuccessorWorkflow: mo.PointerToOption(saved.SuccessorWorkflow),
			SuccessorStage:    decodeWorkflowStage(saved.SuccessorStage),
			CreatedAt:         saved.CreatedAt,
		})
	}
	return state.HistoryFacts{
		BackendID:        mo.PointerToOption(record.BackendID),
		Prompt:           mo.PointerToOption(record.Prompt),
		OutputKind:       mo.PointerToOption(record.Kind),
		Text:             mo.PointerToOption(record.Text),
		ToolName:         mo.PointerToOption(record.Tool),
		ToolCallID:       mo.PointerToOption(record.ToolID),
		ToolSubject:      mo.PointerToOption(record.ToolSubject),
		ToolArgs:         record.ToolArgs,
		Failed:           mo.PointerToOption(record.Failed),
		Outcome:          mo.PointerToOption(record.Outcome),
		Response:         mo.PointerToOption(record.Response),
		Failure:          failure,
		Detail:           mo.PointerToOption(record.Detail),
		PaneScreen:       mo.PointerToOption(record.PaneScreen),
		HandlerID:        mo.PointerToOption(record.HandlerID),
		InstalledVersion: mo.PointerToOption(record.InstalledVersion),
		Workflow:         wf,
	}, nil
}

func decodeWorkflowStage(stage *workflowStageRecord) mo.Option[workflow.StageRef] {
	if stage == nil {
		return mo.None[workflow.StageRef]()
	}
	return mo.Some(workflow.StageRef{
		ID:      stage.ID,
		Summary: stage.Summary,
	})
}

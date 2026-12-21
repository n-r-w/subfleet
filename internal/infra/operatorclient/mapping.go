package operatorclient

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

// mapSessions converts Operator API session DTOs to watch usecase values.
func mapSessions(items []operator.Session) []watchuc.Session {
	if items == nil {
		return nil
	}
	out := make([]watchuc.Session, len(items))
	for i := range items {
		s := &items[i]
		out[i] = watchuc.Session{
			ID:             s.Id,
			OrchestratorID: s.OrchestratorId,
			LocalSessionID: s.LocalSessionId,
			Initiator:      s.Initiator,
			Agent:          s.Agent,
			Backend:        s.Backend,
			BackendAgent:   mo.PointerToOption(s.BackendAgent),
			Model:          mo.PointerToOption(s.Model),
			Thinking:       mo.PointerToOption(s.Thinking),
			Description:    s.Description,
			CWD:            s.Cwd,
			PhysicalCWD:    s.PhysicalCwd,
			Status:         watchuc.SessionStatus(s.Status),
			Failure:        mapFailure(s.Failure),
			WriteFault:     mapFailure(s.WriteFault),
			LastEventSeq:   s.LastEventSeq,
			CreatedAt:      s.CreatedAt,
			UpdatedAt:      s.UpdatedAt,
		}
	}
	return out
}

// mapFailure converts an optional Operator API failure DTO to a watch failure.
func mapFailure(src *operator.Failure) mo.Option[watchuc.Failure] {
	if src == nil {
		return mo.None[watchuc.Failure]()
	}
	return mo.Some(watchuc.Failure{
		Code:           src.Code,
		Message:        src.Message,
		Uncertain:      src.Uncertain,
		MayHaveEffects: mo.PointerToOption(src.MayHaveEffects),
	})
}

// mapWorkflowRuns converts Operator API workflow run DTOs to watch usecase values.
func mapWorkflowRuns(items []operator.WorkflowRun) []watchuc.WorkflowRun {
	if items == nil {
		return nil
	}
	out := make([]watchuc.WorkflowRun, len(items))
	for i := range items {
		r := &items[i]
		out[i] = watchuc.WorkflowRun{
			RunID:          r.RunId,
			WorkflowID:     r.WorkflowId,
			StageID:        r.StageId,
			StageSummary:   mo.PointerToOption(r.StageSummary),
			Status:         watchuc.WorkflowRunStatus(r.Status),
			Revision:       r.Revision,
			Initiator:      r.Initiator,
			Agent:          mo.PointerToOption(r.Agent),
			OrchestratorID: mo.PointerToOption(r.OrchestratorId),
			SessionID:      mo.PointerToOption(r.SessionId),
			SuccessorID:    mo.PointerToOption(r.SuccessorId),
			Description:    mo.PointerToOption(r.Description),
			CWD:            r.Cwd,
			PhysicalCWD:    r.PhysicalCwd,
			GitCommonDir:   mo.PointerToOption(r.GitCommonDir),
			Events:         mapWorkflowEvents(r.Events),
			CreatedAt:      r.CreatedAt,
			UpdatedAt:      r.UpdatedAt,
		}
	}
	return out
}

// mapWorkflowEvents converts Operator API workflow event DTOs to watch usecase values.
func mapWorkflowEvents(items []operator.WorkflowEvent) []watchuc.WorkflowEvent {
	if items == nil {
		return nil
	}
	out := make([]watchuc.WorkflowEvent, len(items))
	for i := range items {
		out[i] = mapWorkflowEvent(&items[i])
	}
	return out
}

// mapWorkflowEvent converts an Operator API workflow event DTO to a watch workflow event.
func mapWorkflowEvent(ev *operator.WorkflowEvent) watchuc.WorkflowEvent {
	return watchuc.WorkflowEvent{
		RunID:               ev.RunId,
		WorkflowID:          ev.WorkflowId,
		Revision:            ev.Revision,
		Kind:                watchuc.WorkflowEventKind(ev.Kind),
		From:                mapWorkflowStage(ev.From),
		To:                  mapWorkflowStage(ev.To),
		Ground:              mo.PointerToOption(ev.Ground),
		Basis:               mo.PointerToOption(ev.Basis),
		Reason:              mo.PointerToOption(ev.Reason),
		SuccessorID:         mo.PointerToOption(ev.SuccessorId),
		SuccessorWorkflowID: mo.PointerToOption(ev.SuccessorWorkflowId),
		SuccessorStage:      mapWorkflowStage(ev.SuccessorStage),
		CreatedAt:           ev.CreatedAt,
	}
}

// mapWorkflowStage converts an optional Operator API stage DTO to a watch stage reference.
func mapWorkflowStage(src *operator.WorkflowStage) mo.Option[watchuc.WorkflowStage] {
	if src == nil {
		return mo.None[watchuc.WorkflowStage]()
	}
	return mo.Some(watchuc.WorkflowStage{
		ID:      src.Id,
		Summary: src.Summary,
	})
}

// mapWorkflowErrors converts Operator API workflow error DTOs to watch usecase values.
func mapWorkflowErrors(items []operator.WorkflowError) []watchuc.WorkflowError {
	if items == nil {
		return nil
	}
	out := make([]watchuc.WorkflowError, len(items))
	for i := range items {
		e := &items[i]
		out[i] = watchuc.WorkflowError{
			OccurredAt:  e.OccurredAt,
			Operation:   e.Operation,
			Message:     e.Message,
			Initiator:   mo.PointerToOption(e.Initiator),
			PhysicalCWD: mo.PointerToOption(e.PhysicalCwd),
			RunID:       mo.PointerToOption(e.RunId),
			SessionID:   mo.PointerToOption(e.SessionId),
		}
	}
	return out
}

// mapHistoryEvent converts an Operator API SSE history frame into a domain HistoryEvent.
func mapHistoryEvent(ev *operator.HistoryEvent) execution.HistoryEvent {
	p := &ev.Payload
	var outputKind mo.Option[execution.OutputKind]
	if p.Kind != nil {
		outputKind = mo.Some(execution.OutputKind(*p.Kind))
	}
	var outcome mo.Option[execution.Outcome]
	if p.Outcome != nil {
		outcome = mo.Some(execution.Outcome(*p.Outcome))
	}
	return execution.HistoryEvent{
		CreatedAt:    ev.CreatedAt,
		Kind:         execution.EventKind(ev.Kind),
		PromptNumber: ev.PromptNumber,
		Seq:          ev.Seq,
		SessionID:    ev.SessionId,
		Facts: execution.HistoryFacts{
			// Watch does not project backend identities, terminal screens or launch metadata.
			BackendID:        mo.None[string](),
			PaneScreen:       mo.None[string](),
			HandlerID:        mo.None[string](),
			InstalledVersion: mo.None[string](),
			ToolArgs:         p.Args,
			Detail:           mo.PointerToOption(p.Detail),
			Failure:          mapHistoryFailure(p.Failure),
			Failed:           mo.PointerToOption(p.IsError),
			OutputKind:       outputKind,
			Outcome:          outcome,
			StoppedBy:        mo.PointerToOption(p.StoppedBy),
			Prompt:           mo.PointerToOption(p.Prompt),
			Response:         mo.PointerToOption(p.Response),
			ToolSubject:      mo.PointerToOption(p.Subject),
			Text:             mo.PointerToOption(p.Text),
			ToolName:         mo.PointerToOption(p.Tool),
			ToolServer:       mo.PointerToOption(p.ToolServer),
			ToolOutput:       mo.PointerToOption(p.ToolOutput),
			ToolCallID:       mo.PointerToOption(p.ToolId),
			Workflow:         mapHistoryWorkflow(p.Workflow),
		},
	}
}

// mapHistoryFailure converts an optional Operator API failure DTO into a domain HistoryFailure.
func mapHistoryFailure(src *operator.Failure) mo.Option[execution.HistoryFailure] {
	if src == nil {
		return mo.None[execution.HistoryFailure]()
	}
	return mo.Some(execution.HistoryFailure{
		Code:           src.Code,
		Message:        src.Message,
		Uncertain:      src.Uncertain,
		MayHaveEffects: mo.PointerToOption(src.MayHaveEffects),
	})
}

// mapHistoryWorkflow converts an optional Operator API workflow event DTO into a domain workflow.Event.
func mapHistoryWorkflow(ev *operator.WorkflowEvent) mo.Option[workflow.Event] {
	if ev == nil {
		return mo.None[workflow.Event]()
	}
	return mo.Some(workflow.Event{
		RunID:             ev.RunId,
		WorkflowID:        ev.WorkflowId,
		Revision:          ev.Revision,
		Kind:              workflow.EventKind(ev.Kind),
		From:              mapHistoryStage(ev.From),
		To:                mapHistoryStage(ev.To),
		Ground:            mo.PointerToOption(ev.Ground),
		Basis:             mo.PointerToOption(ev.Basis),
		Reason:            mo.PointerToOption(ev.Reason),
		SuccessorID:       mo.PointerToOption(ev.SuccessorId),
		SuccessorWorkflow: mo.PointerToOption(ev.SuccessorWorkflowId),
		SuccessorStage:    mapHistoryStage(ev.SuccessorStage),
		CreatedAt:         ev.CreatedAt,
	})
}

// mapHistoryStage converts an optional Operator API stage DTO into a domain workflow.StageRef.
func mapHistoryStage(src *operator.WorkflowStage) mo.Option[workflow.StageRef] {
	if src == nil {
		return mo.None[workflow.StageRef]()
	}
	return mo.Some(workflow.StageRef{
		ID:      src.Id,
		Summary: src.Summary,
	})
}

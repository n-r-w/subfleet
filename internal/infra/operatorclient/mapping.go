package operatorclient

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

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
			AttachHint:     mapAttachHint(s.AttachHint),
			LastEventSeq:   s.LastEventSeq,
			CreatedAt:      s.CreatedAt,
			UpdatedAt:      s.UpdatedAt,
		}
	}
	return out
}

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

func mapAttachHint(src *operator.AttachHint) mo.Option[watchuc.AttachHint] {
	if src == nil {
		return mo.None[watchuc.AttachHint]()
	}
	return mo.Some(watchuc.AttachHint{
		PaneID:     src.PaneId,
		SocketPath: src.SocketPath,
	})
}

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

func mapWorkflowStage(src *operator.WorkflowStage) mo.Option[watchuc.WorkflowStage] {
	if src == nil {
		return mo.None[watchuc.WorkflowStage]()
	}
	return mo.Some(watchuc.WorkflowStage{
		ID:      src.Id,
		Summary: src.Summary,
	})
}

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

func mapHistoryEvent(ev *operator.HistoryEvent) watchuc.HistoryEvent {
	p := &ev.Payload
	var outputKind mo.Option[watchuc.HistoryOutputKind]
	if p.Kind != nil {
		outputKind = mo.Some(watchuc.HistoryOutputKind(*p.Kind))
	}
	var outcome mo.Option[watchuc.HistoryOutcome]
	if p.Outcome != nil {
		outcome = mo.Some(watchuc.HistoryOutcome(*p.Outcome))
	}
	var wf mo.Option[watchuc.WorkflowEvent]
	if p.Workflow != nil {
		wf = mo.Some(mapWorkflowEvent(p.Workflow))
	}
	return watchuc.HistoryEvent{
		CreatedAt:    ev.CreatedAt,
		Kind:         watchuc.HistoryEventKind(ev.Kind),
		PromptNumber: ev.PromptNumber,
		Seq:          ev.Seq,
		SessionID:    ev.SessionId,
		Payload: watchuc.HistoryPayload{
			Args:     p.Args,
			Detail:   mo.PointerToOption(p.Detail),
			Failure:  mapFailure(p.Failure),
			IsError:  mo.PointerToOption(p.IsError),
			Kind:     outputKind,
			Outcome:  outcome,
			Prompt:   mo.PointerToOption(p.Prompt),
			Response: mo.PointerToOption(p.Response),
			Subject:  mo.PointerToOption(p.Subject),
			Text:     mo.PointerToOption(p.Text),
			Tool:     mo.PointerToOption(p.Tool),
			ToolID:   mo.PointerToOption(p.ToolId),
			Workflow: wf,
		},
	}
}

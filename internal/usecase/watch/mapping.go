package watch

import (
	"errors"

	"github.com/samber/mo"

	watchctrl "github.com/n-r-w/subfleet/internal/controller/watch"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// deniedError preserves the original diagnostic string while matching watchctrl.ErrDenied via errors.Is.
type deniedError struct {
	err error // Original scope-denial error returned by the Operator client.
}

// Error returns the complete original diagnostic without altering its wording.
func (e *deniedError) Error() string { return e.err.Error() }

// Unwrap exposes the underlying rejection error to errors.As and errors.Is.
func (e *deniedError) Unwrap() error { return e.err }

// Is reports match against watchctrl.ErrDenied.
func (*deniedError) Is(target error) bool { return target == watchctrl.ErrDenied }

// mapError wraps denied Operator rejections so the controller clears stale data without inspecting HTTP status codes.
func mapError(err error) error {
	if errors.Is(err, ErrScopeDenied) {
		return &deniedError{err: err}
	}
	return err
}

// mapSessions converts Operator session snapshots into controller viewdata records.
func mapSessions(items []Session) []viewdata.Session {
	if items == nil {
		return nil
	}
	out := make([]viewdata.Session, len(items))
	for i := range items {
		s := &items[i]
		out[i] = viewdata.Session{
			ID:             s.ID,
			OrchestratorID: s.OrchestratorID,
			LocalSessionID: s.LocalSessionID,
			Initiator:      s.Initiator,
			Agent:          s.Agent,
			Backend:        s.Backend,
			BackendAgent:   s.BackendAgent,
			Model:          s.Model,
			Thinking:       s.Thinking,
			Description:    s.Description,
			CWD:            s.CWD,
			PhysicalCWD:    s.PhysicalCWD,
			Status:         viewdata.SessionStatus(s.Status),
			WriteFault:     mapWriteFault(s.WriteFault),
			LastEventSeq:   s.LastEventSeq,
			CreatedAt:      s.CreatedAt,
			UpdatedAt:      s.UpdatedAt,
		}
	}
	return out
}

// mapWriteFault converts an optional Operator write fault into viewdata format.
func mapWriteFault(src mo.Option[Failure]) mo.Option[viewdata.WriteFault] {
	f, ok := src.Get()
	if !ok {
		return mo.None[viewdata.WriteFault]()
	}
	return mo.Some(viewdata.WriteFault{
		Code:           f.Code,
		Message:        f.Message,
		Uncertain:      f.Uncertain,
		MayHaveEffects: f.MayHaveEffects,
	})
}

// mapWorkflowRuns converts Operator workflow run snapshots into controller viewdata records.
func mapWorkflowRuns(items []WorkflowRun) []viewdata.WorkflowRun {
	if items == nil {
		return nil
	}
	out := make([]viewdata.WorkflowRun, len(items))
	for i := range items {
		r := &items[i]
		out[i] = viewdata.WorkflowRun{
			RunID:          r.RunID,
			WorkflowID:     r.WorkflowID,
			StageID:        r.StageID,
			StageSummary:   r.StageSummary,
			Status:         viewdata.WorkflowRunStatus(r.Status),
			Revision:       r.Revision,
			Initiator:      r.Initiator,
			Agent:          r.Agent,
			OrchestratorID: r.OrchestratorID,
			SessionID:      r.SessionID,
			SuccessorID:    r.SuccessorID,
			Description:    r.Description,
			CWD:            r.CWD,
			PhysicalCWD:    r.PhysicalCWD,
			GitCommonDir:   r.GitCommonDir,
			Events:         mapWorkflowEvents(r.Events),
			CreatedAt:      r.CreatedAt,
			UpdatedAt:      r.UpdatedAt,
		}
	}
	return out
}

// mapWorkflowEvents converts a slice of Operator workflow events into viewdata records.
func mapWorkflowEvents(items []WorkflowEvent) []viewdata.WorkflowEvent {
	if items == nil {
		return nil
	}
	out := make([]viewdata.WorkflowEvent, len(items))
	for i := range items {
		out[i] = mapWorkflowEvent(&items[i])
	}
	return out
}

// mapWorkflowEvent converts one Operator workflow event into a viewdata record.
func mapWorkflowEvent(ev *WorkflowEvent) viewdata.WorkflowEvent {
	return viewdata.WorkflowEvent{
		RunID:               ev.RunID,
		WorkflowID:          ev.WorkflowID,
		Revision:            ev.Revision,
		Kind:                viewdata.WorkflowEventKind(ev.Kind),
		From:                mapWorkflowStage(ev.From),
		To:                  mapWorkflowStage(ev.To),
		Ground:              ev.Ground,
		Basis:               ev.Basis,
		Reason:              ev.Reason,
		SuccessorID:         ev.SuccessorID,
		SuccessorWorkflowID: ev.SuccessorWorkflowID,
		SuccessorStage:      mapWorkflowStage(ev.SuccessorStage),
		CreatedAt:           ev.CreatedAt,
	}
}

// mapWorkflowStage converts an optional Operator workflow stage into viewdata format.
func mapWorkflowStage(src mo.Option[WorkflowStage]) mo.Option[viewdata.WorkflowStage] {
	st, ok := src.Get()
	if !ok {
		return mo.None[viewdata.WorkflowStage]()
	}
	return mo.Some(viewdata.WorkflowStage{
		ID:      st.ID,
		Summary: st.Summary,
	})
}

// mapWorkflowErrors converts Operator workflow error snapshots into controller viewdata records.
func mapWorkflowErrors(items []WorkflowError) []viewdata.WorkflowError {
	if items == nil {
		return nil
	}
	out := make([]viewdata.WorkflowError, len(items))
	for i := range items {
		e := &items[i]
		out[i] = viewdata.WorkflowError{
			OccurredAt:  e.OccurredAt,
			Operation:   e.Operation,
			Message:     e.Message,
			Initiator:   e.Initiator,
			PhysicalCWD: e.PhysicalCWD,
			RunID:       e.RunID,
			SessionID:   e.SessionID,
		}
	}
	return out
}

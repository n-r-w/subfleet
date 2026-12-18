package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// GetSessions returns the operator's selected session summaries.
func (s *Service) GetSessions(
	ctx context.Context, req operator.GetSessionsRequestObject,
) (operator.GetSessionsResponseObject, error) {
	view, err := s.inspection.ListSessions(ctx, SessionSelection{
		Initiator:    mo.PointerToOption(req.Params.Agent),
		Project:      mo.PointerToOption(req.Params.Project),
		GitCommonDir: mo.PointerToOption(req.Params.GitCommonDir),
	})
	if err != nil {
		return listError(err), nil
	}
	sessions := make([]operator.Session, 0, len(view.Sessions))
	for i := range view.Sessions {
		sessions = append(sessions, sessionResponse(&view.Sessions[i]))
	}
	return operator.GetSessions200JSONResponse{
		Agent:    view.Initiator.ToPointer(),
		Sessions: sessions,
	}, nil
}

// listError preserves the diagnostic in the generated list error response.
func listError(err error) operator.GetSessionsResponseObject {
	detail := inspectionError(err)
	switch inspectionStatus(err) {
	case http.StatusBadRequest:
		return operator.GetSessions400JSONResponse(detail)

	default:
		return operator.GetSessions500JSONResponse(detail)
	}
}

// sessionResponse maps the inspected session and its independent live write fault.
func sessionResponse(summary *SessionSummary) operator.Session {
	view := summary.View.Current()
	var outcome *operator.SessionOutcome
	if value, ok := view.Outcome.Get(); ok {
		outcome = new(operator.SessionOutcome(value))
	}
	var attach *operator.AttachHint
	if value := summary.AttachHint; value != (execution.AttachHint{}) {
		attach = &operator.AttachHint{
			SocketPath: value.SocketPath,
			PaneId:     value.PaneID,
		}
	}
	return operator.Session{
		Id:               view.ID,
		LocalSessionId:   view.LocalID,
		OrchestratorId:   summary.Owner,
		Initiator:        summary.Initiator,
		Agent:            view.Agent,
		Backend:          summary.Backend,
		BackendAgent:     summary.BackendAgent.ToPointer(),
		Model:            summary.Model.ToPointer(),
		Thinking:         summary.Thinking.ToPointer(),
		Driver:           summary.Driver,
		Cwd:              summary.CWD,
		PhysicalCwd:      summary.PhysicalCWD,
		Description:      view.Description,
		Status:           operator.SessionStatus(view.Status),
		Outcome:          outcome,
		StoppedBy:        view.StoppedBy.ToPointer(),
		Response:         view.Response.ToPointer(),
		Failure:          failureResponse(view.Failure),
		WriteFault:       failureResponse(summary.WriteFault),
		HasRuntime:       view.HasRuntime,
		AttachHint:       attach,
		BackendSessionId: mo.EmptyableToOption(summary.BackendID).ToPointer(),
		HandlerId:        mo.EmptyableToOption(summary.HandlerID).ToPointer(),
		InstalledVersion: mo.EmptyableToOption(summary.InstalledVersion).ToPointer(),
		PromptNumber:     summary.PromptNumber,
		LastEventSeq:     view.LastSeq,
		CreatedAt:        summary.CreatedAt,
		UpdatedAt:        summary.UpdatedAt,
		LastTurnAt:       summary.LastTurnAt.ToPointer(),
	}
}

// failureResponse keeps the original classified cause if one is present.
func failureResponse(failure mo.Option[execution.FailureError]) *operator.Failure {
	value, ok := failure.Get()
	if !ok {
		return nil
	}
	return &operator.Failure{
		Code:           value.Code,
		Message:        value.Error(),
		Uncertain:      value.Uncertain,
		MayHaveEffects: mo.EmptyableToOption(value.MayHaveEffects).ToPointer(),
	}
}

// inspectionError preserves the operator diagnostic, including rejected selectors.
func inspectionError(err error) operator.ErrorDetail {
	return operator.ErrorDetail{Error: err.Error()}
}

// inspectionStatus maps inspection failures before any success response has started.
func inspectionStatus(err error) int {
	switch {
	case errors.Is(err, ErrInvalidProject):
		return http.StatusBadRequest

	case errors.Is(err, ErrUnknownSession):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

// writeOperatorError emits the Operator error body before streaming or generated binding starts.
func writeOperatorError(ctx context.Context, w http.ResponseWriter, status int, err error) {
	const writeError = "write Operator HTTP error"
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(status)
	if writeErr := json.MarshalWrite(w, inspectionError(err)); writeErr != nil {
		slog.ErrorContext(ctx, writeError, "error", writeErr)
	}
}

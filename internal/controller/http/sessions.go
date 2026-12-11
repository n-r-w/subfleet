package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// GetSessions returns the operator's selected session summaries.
func (s *Service) GetSessions(
	ctx context.Context, req operator.GetSessionsRequestObject,
) (operator.GetSessionsResponseObject, error) {
	view, err := s.inspection.ListSessions(ctx, SessionSelection{
		Caller:       mo.PointerToOption(req.Params.Caller),
		Projects:     mo.PointerToOption(req.Params.Project).OrEmpty(),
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
		Caller:   view.Caller.ToPointer(),
		Sessions: sessions,
	}, nil
}

// listError preserves the diagnostic in the generated list error response.
func listError(err error) operator.GetSessionsResponseObject {
	detail := operator.ErrorDetail{Error: err.Error()}
	switch inspectionStatus(err) {
	case http.StatusBadRequest:
		return operator.GetSessions400JSONResponse(detail)
	case http.StatusForbidden:
		return operator.GetSessions403JSONResponse(detail)
	default:
		return operator.GetSessions500JSONResponse(detail)
	}
}

// sessionResponse maps the inspected data without exposing credentials or opaque launch state.
func sessionResponse(summary *SessionSummary) operator.Session {
	view := &summary.View
	var outcome *operator.SessionOutcome
	if value, ok := view.Outcome.Get(); ok {
		outcome = new(operator.SessionOutcome(value))
	}
	var attach *operator.AttachHint
	if value := summary.AttachHint; value != (state.AttachHint{}) {
		attach = &operator.AttachHint{
			SocketPath: value.SocketPath,
			PaneId:     value.PaneID,
		}
	}
	return operator.Session{
		Id:               view.ID,
		LocalSessionId:   view.LocalID,
		OrchestratorId:   summary.Owner,
		Caller:           summary.Caller,
		Agent:            view.Agent,
		Backend:          summary.Backend,
		BackendAgent:     summary.BackendAgent.ToPointer(),
		Model:            summary.Model.ToPointer(),
		Driver:           summary.Driver,
		Cwd:              summary.CWD,
		PhysicalCwd:      summary.PhysicalCWD,
		Description:      view.Description,
		Status:           operator.SessionStatus(view.Status),
		Outcome:          outcome,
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
func failureResponse(failure mo.Option[state.FailureError]) *operator.Failure {
	value, ok := failure.Get()
	if !ok {
		return nil
	}
	return &operator.Failure{
		Code:           value.Code,
		Message:        value.Message,
		Uncertain:      value.Uncertain,
		MayHaveEffects: mo.EmptyableToOption(value.MayHaveEffects).ToPointer(),
	}
}

// inspectionStatus maps inspection failures before any success response has started.
func inspectionStatus(err error) int {
	switch {
	case errors.Is(err, ErrInvalidProject):
		return http.StatusBadRequest
	case errors.Is(err, ErrCallerDenied):
		return http.StatusForbidden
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
	if writeErr := json.MarshalWrite(w, operator.ErrorDetail{Error: err.Error()}); writeErr != nil {
		slog.ErrorContext(ctx, writeError, "error", writeErr)
	}
}

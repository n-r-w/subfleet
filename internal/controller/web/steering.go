package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// MaxSteeringPageSize bounds both pinned and continuation correction pages.
const MaxSteeringPageSize = 50

// GetSteering reads the next page of pending corrections.
func (s *Service) GetSteering(
	ctx context.Context,
	req webapi.GetSteeringRequestObject,
) (webapi.GetSteeringResponseObject, error) {
	after, limit := lo.FromPtr(req.Params.AfterCursor), lo.FromPtrOr(req.Params.Limit, MaxSteeringPageSize)
	if after < 0 || limit < 1 || limit > MaxSteeringPageSize {
		return webapi.GetSteering400JSONResponse{
			Error: "after_cursor must be nonnegative and limit must be between 1 and 50",
		}, nil
	}
	page, err := s.monitor.GetSteering(ctx, SteeringQuery{
		ID:          req.Id,
		AfterCursor: after,
		Limit:       limit,
	})
	if err != nil {
		if errors.Is(err, ErrUnknownTask) {
			return webapi.GetSteering404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetSteering500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.GetSteering200JSONResponse{
		Items:            mapSteeringItems(page.Items),
		SteeringTotal:    page.Total,
		SteeringRevision: page.Revision,
		HasMore:          page.HasMore,
	}, nil
}

// correctionCommand keeps the mutation receipt ID separate from the targeted saved correction.
func correctionCommand(kind, task, target, operation, owner string, revision int64) Command {
	cmd := taskCommand(kind, operation, task, "")
	cmd.CorrectionID, cmd.EditOwner, cmd.Revision = target, owner, revision
	return cmd
}

// executeCorrection maps the common command result before selecting its generated response type.
func (s *Service) executeCorrection(ctx context.Context, cmd Command) (webapi.WebReceipt, webapi.WebCommandError, int) {
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return mapReceipt(receipt), webapi.WebCommandError{}, http.StatusAccepted
	}
	detail, status := commandError(err)
	return webapi.WebReceipt{}, detail, status
}

// HoldSteering acquires the editor for a saved correction.
func (s *Service) HoldSteering(
	ctx context.Context,
	req webapi.HoldSteeringRequestObject,
) (webapi.HoldSteeringResponseObject, error) {
	b := req.Body
	cmd := correctionCommand(chat.SteerHold, req.Id, req.OperationId, b.OperationId, b.EditOwner, b.ExpectedRevision)
	receipt, detail, status := s.executeCorrection(ctx, cmd)
	switch status {
	case http.StatusAccepted:
		return webapi.HoldSteering202JSONResponse(receipt), nil
	case http.StatusBadRequest:
		return webapi.HoldSteering400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.HoldSteering409JSONResponse(detail), nil
	default:
		return webapi.HoldSteering500JSONResponse(detail), nil
	}
}

// SaveSteering saves the correction and releases its editor.
func (s *Service) SaveSteering(
	ctx context.Context,
	req webapi.SaveSteeringRequestObject,
) (webapi.SaveSteeringResponseObject, error) {
	var b webapi.WebSteeringEdit
	if err := readMetadata(req.Body, &b); err != nil {
		return webapi.SaveSteering400JSONResponse(uploadError(fieldMetadata, err)), nil
	}
	cmd := correctionCommand(chat.SteerSave, req.Id, req.OperationId, b.OperationId, b.EditOwner, b.ExpectedRevision)
	cmd.Text, cmd.Binding = b.Text, promptBinding(b.Binding)
	if issue := cmd.readImages(req.Body, b.ImageIds); issue != nil {
		return webapi.SaveSteering400JSONResponse(*issue), nil
	}
	receipt, detail, status := s.executeCorrection(ctx, cmd)
	switch status {
	case http.StatusAccepted:
		return webapi.SaveSteering202JSONResponse(receipt), nil
	case http.StatusBadRequest:
		return webapi.SaveSteering400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.SaveSteering409JSONResponse(detail), nil
	default:
		return webapi.SaveSteering500JSONResponse(detail), nil
	}
}

// CancelSteeringEdit releases the editor without replacing the saved correction.
func (s *Service) CancelSteeringEdit(
	ctx context.Context,
	req webapi.CancelSteeringEditRequestObject,
) (webapi.CancelSteeringEditResponseObject, error) {
	b := req.Body
	cmd := correctionCommand(chat.SteerCancel, req.Id, req.OperationId, b.OperationId, b.EditOwner, b.ExpectedRevision)
	receipt, detail, status := s.executeCorrection(ctx, cmd)
	switch status {
	case http.StatusAccepted:
		return webapi.CancelSteeringEdit202JSONResponse(receipt), nil
	case http.StatusBadRequest:
		return webapi.CancelSteeringEdit400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.CancelSteeringEdit409JSONResponse(detail), nil
	default:
		return webapi.CancelSteeringEdit500JSONResponse(detail), nil
	}
}

// WithdrawSteering removes an eligible correction before dispatch.
func (s *Service) WithdrawSteering(
	ctx context.Context,
	req webapi.WithdrawSteeringRequestObject,
) (webapi.WithdrawSteeringResponseObject, error) {
	b := req.Params
	cmd := correctionCommand(chat.SteerWithdraw, req.Id, req.OperationId, b.OperationId, "", b.ExpectedRevision)
	receipt, detail, status := s.executeCorrection(ctx, cmd)
	switch status {
	case http.StatusAccepted:
		return webapi.WithdrawSteering202JSONResponse(receipt), nil
	case http.StatusBadRequest:
		return webapi.WithdrawSteering400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.WithdrawSteering409JSONResponse(detail), nil
	default:
		return webapi.WithdrawSteering500JSONResponse(detail), nil
	}
}

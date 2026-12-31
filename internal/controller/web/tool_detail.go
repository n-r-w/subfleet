package web

import (
	"context"
	"errors"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// Tool detail request validation messages name the invalid address component.
const (
	invalidToolAddress = "id and a positive cursor are required"
	invalidToolSlot    = "slot must be nonnegative"
)

// GetTaskActivityDetail serves the logical tool behind a managed observation.
func (s *Service) GetTaskActivityDetail(
	ctx context.Context, req webapi.GetTaskActivityDetailRequestObject,
) (webapi.GetTaskActivityDetailResponseObject, error) {
	if req.Id == "" || req.Cursor < 1 {
		return webapi.GetTaskActivityDetail400JSONResponse{Error: invalidToolAddress}, nil
	}
	detail, err := s.monitor.GetTaskActivityDetail(ctx, req.Id, req.Cursor)
	if err != nil {
		if errors.Is(err, ErrUnknownTask) || errors.Is(err, ErrAnchorNotFound) {
			return webapi.GetTaskActivityDetail404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetTaskActivityDetail500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.GetTaskActivityDetail200JSONResponse{
		ResolvedCursor: detail.ResolvedCursor,
		Kind:           string(detail.Kind),
		CompletedAt:    detail.CompletedAt.ToPointer(),
		ToolSubject:    optionalStringPtr(detail.ToolSubject),
		ToolPreview:    optionalStringPtr(detail.ToolPreview),
		ToolArgs:       detail.ToolArgs,
		ToolArgLinks:   lo.EmptyableToPtr(mapToolArgLinks(detail.ToolArgLinks)),
		Text:           optionalStringPtr(detail.Text),
		Error:          optionalStringPtr(detail.Error),
		ToolFailed:     mo.EmptyableToOption(detail.ToolFailed).ToPointer(),
		ToolBackground: mo.EmptyableToOption(detail.ToolBackground).ToPointer(),
		NestedTools:    mapNestedTools(detail.NestedTools, true),
	}, nil
}

// GetSessionEntryDetail serves the logical tool at an exact session entry position.
func (s *Service) GetSessionEntryDetail(
	ctx context.Context, req webapi.GetSessionEntryDetailRequestObject,
) (webapi.GetSessionEntryDetailResponseObject, error) {
	if req.Id == "" || req.Cursor < 1 {
		return webapi.GetSessionEntryDetail400JSONResponse{Error: invalidToolAddress}, nil
	}
	if req.Params.Slot < 0 {
		return webapi.GetSessionEntryDetail400JSONResponse{Error: invalidToolSlot}, nil
	}
	detail, err := s.monitor.GetSessionEntryDetail(ctx, req.Id, req.Cursor, req.Params.Slot)
	if err != nil {
		if errors.Is(err, ErrUnknownSession) || errors.Is(err, ErrAnchorNotFound) {
			return webapi.GetSessionEntryDetail404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetSessionEntryDetail500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.GetSessionEntryDetail200JSONResponse{
		ToolState:      mo.EmptyableToOption(webapi.TranscriptToolState(detail.ToolState)).ToPointer(),
		CompletedAt:    detail.CompletedAt.ToPointer(),
		Subject:        optionalStringPtr(detail.Subject),
		ToolPreview:    optionalStringPtr(detail.ToolPreview),
		ToolArgs:       mapTranscriptToolArguments(detail.ToolArgs),
		Result:         optionalStringPtr(detail.Result),
		Detail:         optionalStringPtr(detail.Detail),
		ToolBackground: mo.EmptyableToOption(detail.ToolBackground).ToPointer(),
		NestedTools:    mapNestedTools(detail.NestedTools, true),
	}, nil
}

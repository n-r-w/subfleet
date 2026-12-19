package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// mapImages converts domain chat image attachments to Web API payloads.
func mapImages(parts []chat.Image) []webapi.WebImage {
	return lo.Map(parts, func(v chat.Image, _ int) webapi.WebImage {
		return webapi.WebImage{
			Id:        v.ID,
			MediaType: v.MediaType,
			Width:     v.Width,
			Height:    v.Height,
			Size:      v.Size,
		}
	})
}

// optionalImages converts chat images to a slice pointer, returning nil when empty.
func optionalImages(parts []chat.Image) *[]webapi.WebImage {
	if len(parts) == 0 {
		return nil
	}
	return new(mapImages(parts))
}

// imageLimits converts an image budget to Web API limits, returning nil when images are disallowed.
func imageLimits(budget chat.ImageLimits) *webapi.WebImageLimits {
	if budget.Count == 0 {
		return nil
	}
	return &webapi.WebImageLimits{
		MediaTypes:    []string{chat.PNG, chat.JPEG},
		MaxBytes:      chat.MaxImageBytes,
		MaxTotalBytes: budget.Bytes,
		MaxCount:      budget.Count,
		MaxPixels:     chat.MaxPixels,
	}
}

// GetMessageImage reads only the immutable part in the requested chat.
func (s *Service) GetMessageImage(
	ctx context.Context,
	req webapi.GetMessageImageRequestObject,
) (webapi.GetMessageImageResponseObject, error) {
	v, err := s.workbench.MessageImage(ctx, req.Id, req.Part)
	if err != nil {
		d, _ := commandError(err)
		if errors.Is(err, ErrUnknownTask) {
			return webapi.GetMessageImage404JSONResponse(d), nil
		}
		return webapi.GetMessageImage500JSONResponse(d), nil
	}
	if http.DetectContentType(v) == chat.PNG {
		return webapi.GetMessageImage200ImagepngResponse{
			Body:          bytes.NewReader(v),
			ContentLength: int64(len(v)),
		}, nil
	}
	return webapi.GetMessageImage200ImagejpegResponse{
		Body:          bytes.NewReader(v),
		ContentLength: int64(len(v)),
	}, nil
}

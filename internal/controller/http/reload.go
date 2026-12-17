package http

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/api/operator"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// ReloadPath is the operator route whose admitted replies drain independently of ordinary requests.
const ReloadPath = "/api/v1/reload"

// PostReload reports rejection or successful publication with an optional original cleanup warning.
func (s *Service) PostReload(
	ctx context.Context,
	_ operator.PostReloadRequestObject,
) (operator.PostReloadResponseObject, error) {
	warning, err := s.reloader.Reload(ctx)
	if errors.Is(err, policy.ErrReloadClosed) {
		return operator.PostReload503JSONResponse{Error: err.Error()}, nil
	}
	if err != nil {
		//nolint:nilerr // A typed error response is not a handler failure.
		return operator.PostReload400JSONResponse{Error: err.Error()}, nil
	}
	var message *string
	if warning != nil {
		message = new(warning.Error())
	}
	return operator.PostReload200JSONResponse{
		Applied: true,
		Warning: message,
	}, nil
}

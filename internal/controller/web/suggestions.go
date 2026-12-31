package web

import (
	"context"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// RequestPromptSuggestion starts generation or returns the latest poll result.
func (s *Service) RequestPromptSuggestion(
	ctx context.Context,
	req webapi.RequestPromptSuggestionRequestObject,
) (webapi.RequestPromptSuggestionResponseObject, error) {
	result := s.suggestions.Request(ctx, req.Id)
	return webapi.RequestPromptSuggestion200JSONResponse{
		Suggestion: result.Suggestion,
		Pending:    result.Pending,
		TurnId:     result.TurnID,
	}, nil
}

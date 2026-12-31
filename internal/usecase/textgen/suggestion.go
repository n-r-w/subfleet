package textgen

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
)

// OpenSuggestion selects a backend once and transfers its generation settings to the requesting epoch.
func (s *Service) OpenSuggestion(ctx context.Context, req suggestions.OpenRequest) (suggestions.Session, error) {
	selected, err := s.selectCandidate(ctx, req.Backend)
	if err != nil {
		return Shadow{}, err
	}
	return selected.generator.OpenShadow(ctx, Request{
		Backend:      selected.backend.Config,
		Model:        mo.EmptyableToOption(req.Model),
		Thinking:     mo.EmptyableToOption(req.Effort),
		SystemPrompt: req.System,
		Prompt:       "",
	})
}

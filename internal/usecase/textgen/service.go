package textgen

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// Service selects eligible backends and executes stateless one-shot text generation calls.
type Service struct {
	catalog       CatalogReader
	registrations []Registration
}

// Assert that Service satisfies the Git drafting and chat title text runner contracts.
var (
	_ gitopsuc.TextRunner    = (*Service)(nil)
	_ chattitleuc.TextRunner = (*Service)(nil)
)

// candidate pairs one eligible catalog entry with its resolved generator and priority rank.
type candidate struct {
	backend   CatalogBackend // Configured catalog entry and live availability.
	generator Generator      // Registered one-shot generator handling backend's driver.
	rank      int            // Priority index from registration order.
}

// New constructs a stateless text generation service for the given driver registrations in priority order.
func New(catalog CatalogReader, registrations []Registration) *Service {
	return &Service{
		catalog:       catalog,
		registrations: slices.Clone(registrations),
	}
}

// Backends lists eligible configured backends ordered by registration rank then name.
func (s *Service) Backends(ctx context.Context) []domaintextgen.Backend {
	eligible := s.candidates(ctx)
	result := make([]domaintextgen.Backend, 0, len(eligible))
	for i := range eligible {
		backend := &eligible[i].backend
		result = append(result, domaintextgen.Backend{
			Name:       backend.Name,
			Available:  backend.Available,
			Diagnostic: backend.Diagnostic,
		})
	}
	return result
}

// IsConfigured reports whether name identifies an eligible configured backend.
func (s *Service) IsConfigured(ctx context.Context, name string) bool {
	if name == "" {
		return false
	}
	eligible := s.candidates(ctx)
	for i := range eligible {
		if eligible[i].backend.Name == name {
			return true
		}
	}
	return false
}

// ValidateBackend returns a settings validator rejecting unknown or ineligible non-empty backend names.
func (s *Service) ValidateBackend(
	field string,
) func(context.Context, settings.Scope, map[string]settings.Value, map[string]settings.Value) []settings.FieldError {
	return func(
		ctx context.Context, _ settings.Scope, effective, _ map[string]settings.Value,
	) []settings.FieldError {
		name := effective[field].String
		if name == "" || s.IsConfigured(ctx, name) {
			return nil
		}
		return []settings.FieldError{{
			Field:   field,
			Message: fmt.Sprintf("backend %q is not configured for text generation", name),
		}}
	}
}

// Generate selects an explicit or automatic eligible backend and executes one isolated generation.
func (s *Service) Generate(ctx context.Context, prompt domaintextgen.Prompt) (domaintextgen.Completion, error) {
	selected, err := s.selectCandidate(ctx, prompt.Backend)
	if err != nil {
		return domaintextgen.Completion{
			Text:    "",
			Backend: prompt.Backend,
		}, err
	}
	text, err := selected.generator.GenerateText(ctx, Request{
		Backend:      selected.backend.Config,
		Model:        prompt.Model,
		Thinking:     prompt.Thinking,
		SystemPrompt: prompt.SystemPrompt,
		Prompt:       prompt.Input,
	})
	return domaintextgen.Completion{
		Text:    text,
		Backend: selected.backend.Name,
	}, err
}

// selectCandidate resolves an explicit eligible backend or the first available candidate in priority order.
func (s *Service) selectCandidate(ctx context.Context, explicit string) (candidate, error) {
	eligible := s.candidates(ctx)
	if explicit != "" {
		for i := range eligible {
			if eligible[i].backend.Name != explicit {
				continue
			}
			if !eligible[i].backend.Available {
				return candidate{}, fmt.Errorf(
					"text generation backend %q is unavailable: %w",
					explicit,
					domaintextgen.ErrNoBackend,
				)
			}
			return eligible[i], nil
		}
		return candidate{}, fmt.Errorf(
			"backend %q is not configured for text generation: %w",
			explicit,
			domaintextgen.ErrNoBackend,
		)
	}
	for i := range eligible {
		if eligible[i].backend.Available {
			return eligible[i], nil
		}
	}
	return candidate{}, domaintextgen.ErrNoBackend
}

// candidates filters catalog backends to registered, eligible launches sorted by registration rank then name.
func (s *Service) candidates(ctx context.Context) []candidate {
	backends := s.catalog.Backends(ctx)
	eligible := make([]candidate, 0, len(backends))
	for i := range backends {
		gen, rank, ok := s.generatorFor(backends[i].Config.Driver)
		if !ok {
			continue
		}
		if checker, hasCheck := gen.(EligibilityChecker); hasCheck {
			if checker.CheckTextGen(backends[i].Config) != nil {
				continue
			}
		}
		eligible = append(eligible, candidate{
			backend:   backends[i],
			generator: gen,
			rank:      rank,
		})
	}
	slices.SortFunc(eligible, func(a, b candidate) int {
		if rankCmp := cmp.Compare(a.rank, b.rank); rankCmp != 0 {
			return rankCmp
		}
		return cmp.Compare(a.backend.Name, b.backend.Name)
	})
	return eligible
}

// generatorFor returns the registered generator and priority rank for a driver kind.
func (s *Service) generatorFor(kind driver.Kind) (Generator, int, bool) {
	for rank, entry := range s.registrations {
		if entry.Driver == kind && entry.Generator != nil {
			return entry.Generator, rank, true
		}
	}
	return nil, 0, false
}

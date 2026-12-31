package textgen

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
)

// Selection and display-diagnostic message templates shared across validation, listing, and dispatch.
const (
	errBackendNotConfiguredFormat       = "backend %q is not configured for text generation"
	errBackendUnavailableFormat         = "text generation backend %q is unavailable"
	displayExecutableNotFoundPrefix     = "Executable not found: "
	displayExecutableNotPermittedPrefix = "Executable not permitted: "
)

// Service selects eligible backends for one-shot and conversational text generation.
type Service struct {
	catalog CatalogReader
	// registrations lists supported drivers in descending automatic-selection priority order.
	registrations []Registration
}

// Assert that Service satisfies the Git drafting, chat title and suggestion contracts.
var (
	_ gitopsuc.TextRunner    = (*Service)(nil)
	_ chattitleuc.TextRunner = (*Service)(nil)
	_ suggestions.Runner     = (*Service)(nil)
)

// candidate pairs one eligible catalog entry with its resolved generator and priority rank.
type candidate struct {
	backend   CatalogBackend // Configured catalog entry and live availability.
	generator Generator      // Registered one-shot generator handling backend's driver.
	rank      int            // Priority index from registration order.
}

// New constructs a text generation service for the given driver registrations in priority order.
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
			Name:              backend.Name,
			Available:         backend.Available,
			Diagnostic:        backend.Diagnostic,
			DisplayDiagnostic: displayDiagnostic(*backend),
		})
	}
	return result
}

// ValidateBackend returns a settings validator rejecting unknown or ineligible non-empty backend names.
func (s *Service) ValidateBackend(
	field string,
) func(context.Context, settings.Scope, map[string]settings.Value, map[string]settings.Value) []settings.FieldError {
	return func(
		_ context.Context, _ settings.Scope, effective, _ map[string]settings.Value,
	) []settings.FieldError {
		name := effective[field].String
		if name == "" || s.isConfigured(name) {
			return nil
		}
		return []settings.FieldError{{
			Field:   field,
			Message: fmt.Sprintf(errBackendNotConfiguredFormat, name),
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

// isConfigured reports whether name identifies an eligible configured backend without probing CLI availability.
func (s *Service) isConfigured(name string) bool {
	if name == "" {
		return false
	}
	cfg, ok := s.catalog.LookupBackend(name)
	if !ok {
		return false
	}
	_, _, eligible := s.eligibleRegistration(cfg)
	return eligible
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
				detail := fmt.Sprintf(errBackendUnavailableFormat, explicit)
				return candidate{}, &domaintextgen.CommandError{
					Cause:      fmt.Errorf("%s: %w", detail, domaintextgen.ErrNoBackend),
					Diagnostic: detail,
					Stderr:     "",
				}
			}
			return eligible[i], nil
		}
		detail := fmt.Sprintf(errBackendNotConfiguredFormat, explicit)
		return candidate{}, &domaintextgen.CommandError{
			Cause:      fmt.Errorf("%s: %w", detail, domaintextgen.ErrNoBackend),
			Diagnostic: detail,
			Stderr:     "",
		}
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
		gen, rank, ok := s.eligibleRegistration(backends[i].Config)
		if !ok {
			continue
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

// eligibleRegistration resolves a backend's registered generator and verifies optional launch eligibility.
func (s *Service) eligibleRegistration(cfg config.Backend) (Generator, int, bool) {
	gen, rank, ok := s.registrationFor(cfg.Driver)
	if !ok {
		return nil, 0, false
	}
	if checker, hasCheck := gen.(EligibilityChecker); hasCheck {
		if checker.CheckTextGen(cfg) != nil {
			return nil, 0, false
		}
	}
	return gen, rank, true
}

// registrationFor returns the registered generator and priority rank for a driver kind.
func (s *Service) registrationFor(kind driver.Kind) (Generator, int, bool) {
	for rank, entry := range s.registrations {
		if entry.Driver == kind && entry.Generator != nil {
			return entry.Generator, rank, true
		}
	}
	return nil, 0, false
}

// displayDiagnostic classifies typed executable-lookup failures into concise copy while preserving other diagnostics.
func displayDiagnostic(backend CatalogBackend) mo.Option[string] {
	if backend.Failure != nil {
		bin := backend.Config.Bin
		switch {
		case errors.Is(backend.Failure, os.ErrNotExist) || errors.Is(backend.Failure, exec.ErrNotFound):
			return mo.Some(displayExecutableNotFoundPrefix + bin)
		case errors.Is(backend.Failure, os.ErrPermission):
			return mo.Some(displayExecutableNotPermittedPrefix + bin)
		}
	}
	return backend.Diagnostic
}

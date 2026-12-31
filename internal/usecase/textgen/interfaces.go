// Package textgen orchestrates isolated text generation across eligible configured drivers.
package textgen

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=textgen -build_constraint=!integration

// Request supplies fixed backend preferences and optional one-shot input to a driver.
type Request struct {
	Backend      config.Backend    // Configured backend to invoke.
	Model        mo.Option[string] // Explicit model override.
	Thinking     mo.Option[string] // Explicit thinking/reasoning effort override.
	SystemPrompt string            // System instructions governing the response.
	Prompt       string            // Bounded one-shot input; empty when opening a shadow.
}

// Shadow binds backend settings for independent generations with a shared prompt prefix.
type Shadow = suggestions.Session

// Generator supports isolated one-shot calls and cacheable suggestion requests.
type Generator interface {
	// OpenShadow binds the backend, model and fixed instructions for one epoch.
	OpenShadow(ctx context.Context, req Request) (Shadow, error)
	// GenerateText runs one isolated generation and honors caller cancellation.
	GenerateText(ctx context.Context, req Request) (string, error)
}

// EligibilityChecker is optionally implemented by a Generator to exclude incompatible backend launches.
type EligibilityChecker interface {
	// CheckTextGen reports whether the configured backend launch is eligible for one-shot text generation.
	CheckTextGen(backend config.Backend) error
}

// Registration pairs a driver kind with its isolated text generator in priority order.
type Registration struct {
	Driver    driver.Kind // Configured driver kind handled by Generator.
	Generator Generator   // Isolated text generator for Driver.
}

// CatalogBackend combines a configured backend with its live availability status.
type CatalogBackend struct {
	Name       string            // Configured backend name.
	Config     config.Backend    // Backend configuration used for eligibility checks and dispatch.
	Available  bool              // The configured backend passed live availability checks.
	Diagnostic mo.Option[string] // Raw availability failure string, when known.
	Failure    error             // Underlying availability probe error for typed display classification.
}

// CatalogReader supplies configured backend candidates and live availability.
type CatalogReader interface {
	// Backends lists configured backends with current availability checks.
	Backends(ctx context.Context) []CatalogBackend
	// LookupBackend returns one configured backend from the active snapshot without probing CLI availability.
	LookupBackend(name string) (config.Backend, bool)
}

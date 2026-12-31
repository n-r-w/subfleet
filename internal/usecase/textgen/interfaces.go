// Package textgen orchestrates stateless one-shot text generation across eligible configured drivers.
package textgen

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=textgen -build_constraint=!integration

// Request supplies an isolated one-shot generation prompt and backend preferences to a driver.
type Request struct {
	Backend      config.Backend    // Configured backend to invoke.
	Model        mo.Option[string] // Explicit model override.
	Thinking     mo.Option[string] // Explicit thinking/reasoning effort override.
	SystemPrompt string            // System instructions governing the response.
	Prompt       string            // Bounded user input to the generator.
}

// Generator executes a single isolated one-shot text generation without opening a persistent session.
type Generator interface {
	// GenerateText runs one isolated generation and honors caller cancellation.
	GenerateText(ctx context.Context, req Request) (string, error)
}

// EligibilityChecker is optionally implemented by a Generator to exclude incompatible backend launches.
type EligibilityChecker interface {
	// CheckTextGen reports whether the configured backend launch is eligible for one-shot text generation.
	CheckTextGen(backend config.Backend) error
}

// Registration pairs a driver kind with its isolated one-shot text generator in priority order.
type Registration struct {
	Driver    driver.Kind // Configured driver kind handled by Generator.
	Generator Generator   // Isolated one-shot text generator for Driver.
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

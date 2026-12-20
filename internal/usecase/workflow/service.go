// Package workflow authorizes starts and applies changes to explicitly selected runs.
package workflow

import (
	"sync"

	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// Service owns workflow operations, task guidance and the process-local failure view.
type Service struct {
	activation ActivationText
	repo       Repository
	live       LivePublisher
	dirs       ProjectDirResolver
	catalog    Catalog
	mu         sync.Mutex                 // mu guards concurrent access to failures.
	failures   []operator.WorkflowFailure // failures retains the most recent runtime failures.
}

// Service serves the workflow tools, session worker and local operator.
var (
	_ executionuc.ManagedWorkflow  = (*Service)(nil)
	_ lifecycle.Workflows          = (*Service)(nil)
	_ mcp.Workflows                = (*Service)(nil)
	_ executionuc.WorkflowSupport  = (*Service)(nil)
	_ operator.WorkflowDiagnostics = (*Service)(nil)
	_ hook.Workflows               = (*Service)(nil)
)

// New binds run persistence, workspace resolution and catalog publication.
func New(
	repo Repository,
	live LivePublisher,
	dirs ProjectDirResolver,
	catalog Catalog,
	activation ActivationText,
) *Service {
	return &Service{
		activation: activation,
		repo:       repo,
		live:       live,
		dirs:       dirs,
		catalog:    catalog,
		mu:         sync.Mutex{},
		failures:   nil,
	}
}

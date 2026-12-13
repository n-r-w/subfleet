// Package workflow authorizes starts and applies changes to explicitly selected runs.
package workflow

import (
	"sync"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// Service owns manual workflow operations and the process-local failure view.
type Service struct {
	repo     Repository
	dirs     ProjectDirResolver
	catalog  Catalog
	mu       sync.Mutex
	failures []operator.WorkflowFailure
}

// Service serves the workflow tools, session worker and local operator.
var (
	_ mcp.WorkflowUsecase          = (*Service)(nil)
	_ session.WorkflowGuidance     = (*Service)(nil)
	_ operator.WorkflowDiagnostics = (*Service)(nil)
)

// New binds run persistence, workspace resolution and catalog publication.
func New(repo Repository, dirs ProjectDirResolver, catalog Catalog) *Service {
	return &Service{
		repo:     repo,
		dirs:     dirs,
		catalog:  catalog,
		mu:       sync.Mutex{},
		failures: nil,
	}
}

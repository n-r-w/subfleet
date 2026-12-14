// Package workflow authorizes starts and applies changes to explicitly selected runs.
package workflow

import (
	"context"
	"sync"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// SessionEventObserver mirrors committed delegated workflow events into the session journal.
type SessionEventObserver func(context.Context, string, workflow.Event)

// Service owns workflow operations, task guidance and the process-local failure view.
type Service struct {
	activation   ActivationText
	repo         Repository
	dirs         ProjectDirResolver
	catalog      Catalog
	mu           sync.Mutex
	failures     []operator.WorkflowFailure
	sessionEvent SessionEventObserver
}

// Service serves the workflow tools, session worker and local operator.
var (
	_ mcp.WorkflowUsecase          = (*Service)(nil)
	_ session.WorkflowSupport      = (*Service)(nil)
	_ operator.WorkflowDiagnostics = (*Service)(nil)
	_ hook.Workflows               = (*Service)(nil)
)

// New binds run persistence, workspace resolution and catalog publication.
func New(repo Repository, dirs ProjectDirResolver, catalog Catalog, activation ActivationText) *Service {
	return &Service{
		activation:   activation,
		repo:         repo,
		dirs:         dirs,
		catalog:      catalog,
		mu:           sync.Mutex{},
		failures:     nil,
		sessionEvent: nil,
	}
}

// ObserveSessionEvents registers a hook that records committed delegated workflow changes in session history.
func (s *Service) ObserveSessionEvents(observer SessionEventObserver) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionEvent = observer
}

// emitSessionEvent notifies the registered session journal hook for delegated runs.
func (s *Service) emitSessionEvent(ctx context.Context, sessionID mo.Option[string], event workflow.Event) {
	id, delegated := sessionID.Get()
	if !delegated {
		return
	}
	s.mu.Lock()
	observer := s.sessionEvent
	s.mu.Unlock()
	if observer != nil {
		observer(ctx, id, event)
	}
}

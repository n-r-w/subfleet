package gitops

import (
	"context"
	"sync"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// Service coordinates Git operations on a verified checkout.
type Service struct {
	authorizer CheckoutAuthorizer
	git        GitExecutor
	reviews    HostedReviewer
	textGen    TextRunner
	settings   SettingsReader
	live       LiveNotifier
	// mu protects the checkout mutex registry.
	mu sync.Mutex
	// locks serialize writes to each authorized physical checkout root.
	locks map[string]*sync.Mutex
}

// Assert that Service implements the Workbench contract.
var _ web.GitOpsUsecase = (*Service)(nil)

// New constructs the Git operations service with its checkout and writing dependencies.
func New(
	authorizer CheckoutAuthorizer,
	git GitExecutor,
	reviews HostedReviewer,
	textGen TextRunner,
	settingsReader SettingsReader,
	live LiveNotifier,
) *Service {
	return &Service{
		authorizer: authorizer,
		git:        git,
		reviews:    reviews,
		textGen:    textGen,
		settings:   settingsReader,
		live:       live,
		mu:         sync.Mutex{},
		locks:      make(map[string]*sync.Mutex),
	}
}

// lockCheckout serializes local mutations to a physical root until the returned unlock is called.
func (s *Service) lockCheckout(root string) func() {
	s.mu.Lock()
	lock := s.locks[root]
	if lock == nil {
		lock = &sync.Mutex{}
		s.locks[root] = lock
	}
	s.mu.Unlock()

	lock.Lock()
	return lock.Unlock
}

// WritingBackends lists eligible backends, including unavailable installations and their diagnostics.
func (s *Service) WritingBackends(ctx context.Context) ([]gitops.WritingBackend, error) {
	candidates := s.textGen.Backends(ctx)
	result := make([]gitops.WritingBackend, 0, len(candidates))
	for i := range candidates {
		backend := &candidates[i]
		result = append(result, gitops.WritingBackend{
			Name:       backend.Name,
			Available:  backend.Available,
			Diagnostic: backend.Diagnostic,
		})
	}
	return result, nil
}

// authorizeCheckout maps the Workbench selection to the checkout authorization port.
func (s *Service) authorizeCheckout(ctx context.Context, target web.GitCheckoutTarget) (AuthorizedCheckout, error) {
	return s.authorizer.AuthorizeCheckout(ctx, CheckoutAuthTarget{
		TaskID:       mo.TupleToOption(target.Review.TaskID, target.Review.Kind == web.TargetKindTask),
		SessionID:    target.Review.SessionID,
		ProjectKey:   mo.TupleToOption(target.Review.ProjectKey, target.Review.Kind == web.TargetKindProject),
		WorktreeID:   target.Review.WorktreeID,
		WorktreePath: target.Review.WorktreePath,
		ExpectedRoot: target.Root,
	})
}

package gitops

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// Service coordinates Git operations on a verified checkout.
type Service struct {
	authorizer CheckoutAuthorizer
	git        GitExecutor
	reviews    HostedReviewer
	generators []TextGeneratorRegistration
	settings   SettingsReader
	catalog    CatalogReader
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
	generators []TextGeneratorRegistration,
	settingsReader SettingsReader,
	catalog CatalogReader,
	live LiveNotifier,
) *Service {
	return &Service{
		authorizer: authorizer,
		git:        git,
		reviews:    reviews,
		generators: slices.Clone(generators),
		settings:   settingsReader,
		catalog:    catalog,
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

// ValidateWritingSettings builds the RM50 validator without depending on the settings service.
func ValidateWritingSettings(
	catalog CatalogReader,
	generators []TextGeneratorRegistration,
) func(context.Context, settings.Scope, map[string]settings.Value, map[string]settings.Value) []settings.FieldError {
	registered := slices.Clone(generators)
	return func(ctx context.Context, _ settings.Scope, effective, _ map[string]settings.Value) []settings.FieldError {
		name := effective[gitops.FieldBackend].String
		if name == "" {
			return nil
		}
		candidates := writingCandidates(ctx, catalog, registered)
		for i := range candidates {
			if candidates[i].Name == name {
				return nil
			}
		}
		return []settings.FieldError{{
			Field: gitops.FieldBackend, Message: fmt.Sprintf("backend %q is not configured for text generation", name),
		}}
	}
}

// WritingBackends lists eligible backends, including unavailable installations and their diagnostics.
func (s *Service) WritingBackends(ctx context.Context) ([]gitops.WritingBackend, error) {
	candidates := writingCandidates(ctx, s.catalog, s.generators)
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

// generatorFor returns the registered generator and priority rank for a driver kind.
func generatorFor(generators []TextGeneratorRegistration, kind driver.Kind) (TextGenerator, int, bool) {
	for rank, entry := range generators {
		if entry.Driver == kind && entry.Generator != nil {
			return entry.Generator, rank, true
		}
	}
	return nil, 0, false
}

// writingCandidates filters to eligible drivers and orders them by registration priority, then name.
func writingCandidates(
	ctx context.Context, catalog CatalogReader, generators []TextGeneratorRegistration,
) []CatalogBackend {
	backends := catalog.Backends(ctx)
	eligible := make([]CatalogBackend, 0, len(backends))
	for i := range backends {
		if _, _, ok := generatorFor(generators, backends[i].Config.Driver); ok {
			eligible = append(eligible, backends[i])
		}
	}
	slices.SortFunc(eligible, func(a, b CatalogBackend) int {
		_, rankA, _ := generatorFor(generators, a.Config.Driver)
		_, rankB, _ := generatorFor(generators, b.Config.Driver)
		if rankCmp := cmp.Compare(rankA, rankB); rankCmp != 0 {
			return rankCmp
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return eligible
}

// authorizeCheckout maps the Workbench selection to the checkout authorization port.
func (s *Service) authorizeCheckout(ctx context.Context, target web.GitCheckoutTarget) (AuthorizedCheckout, error) {
	return s.authorizer.AuthorizeCheckout(ctx, CheckoutAuthTarget{
		TaskID:       mo.TupleToOption(target.Review.TaskID, target.Review.Kind == web.TargetKindTask),
		SessionID:    target.Review.SessionID,
		ProjectKey:   mo.TupleToOption(target.Review.ProjectKey, target.Review.Kind == web.TargetKindProject),
		WorktreeID:   target.Review.WorktreeID,
		ExpectedRoot: target.Root,
	})
}

package orchestrator

import (
	"context"
	"crypto/rand"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// The live map key identifies one open attempt. Only the handle verifier is durable.
type bridgeListing struct {
	verifier string
	publish  func([]string)
}

// IssueBinding does not authorize requests until Execution commits the verifier.
// Each handle has an independent one-shot discovery signal, including failed opens.
func (s *Service) IssueBinding() executionuc.ManagedProof {
	proof := rand.Text()
	verifier := tokenVerifier(proof)
	attempt := verifier
	ready := make(chan struct{})
	s.mu.Lock()
	var tools []string
	s.listings[attempt] = bridgeListing{
		verifier: verifier,
		publish:  func(names []string) { tools = names; close(ready) },
	}
	s.mu.Unlock()
	return executionuc.ManagedProof{
		Proof:    proof,
		Verifier: verifier,
		Ready:    ready,
		RetryProof: func() (string, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			// Serialize replacement with discovery and retirement. Keep the handle
			// secret intact for driver redaction; the nonce only correlates attempts.
			listing := s.listings[attempt]
			if listing.publish == nil {
				return "", false
			}
			next := proof + "." + rand.Text()
			delete(s.listings, attempt)
			attempt = tokenVerifier(next)
			s.listings[attempt] = listing
			return next, true
		},
		ListedTools: func(ctx context.Context) ([]string, error) {
			select {
			case <-ready:
				return tools, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Retire: func() {
			s.mu.Lock()
			delete(s.listings, attempt)
			s.mu.Unlock()
		},
	}
}

// toolsListed signals once while live. A nil callback marks an already listed binding.
func (s *Service) toolsListed(attempt string, names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if listing := s.listings[attempt]; listing.publish != nil {
		listing.publish(names)
		listing.publish = nil
		s.listings[attempt] = listing
	}
}

// VerifyBinding requires both a live launch and the registration's current verifier.
func (s *Service) VerifyBinding(ctx context.Context, proof string) (mcp.VerifiedBinding, error) {
	const invalid = "invalid managed bridge binding"
	attempt := tokenVerifier(proof)
	s.mu.Lock()
	listing, live := s.listings[attempt]
	s.mu.Unlock()
	if !live {
		return mcp.VerifiedBinding{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	owner, err := s.repo.LookupBinding(ctx, listing.verifier)
	if err != nil {
		return mcp.VerifiedBinding{}, err
	}
	if owner.Binding.Owner == "" {
		return mcp.VerifiedBinding{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	return mcp.VerifiedBinding{
		Binding:     owner.Binding,
		HasSessions: owner.HasSessions,
		HasRuns:     owner.HasRuns,
		ToolsListed: func(names []string) { s.toolsListed(attempt, names) },
	}, nil
}
